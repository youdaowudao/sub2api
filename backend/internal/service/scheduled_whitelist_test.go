//go:build !red_old

package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
)

func TestScheduledWhitelistPauseAffectsOnlyTheSavedIdentityModel(t *testing.T) {
	a := &Account{
		Platform: PlatformGemini, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{"model_mapping": map[string]any{"gemini-pro": "gemini-pro", "gemini-flash": "gemini-flash", "alias": "gemini-pro"}},
		Extra:       map[string]any{"scheduled_whitelist_test": map[string]any{"scope_revision": "r", "paused": map[string]any{"gemini-pro": map[string]any{"plan_id": 1}}}},
	}
	ctx := context.Background()
	if a.IsSchedulableForModelWithContext(ctx, "gemini-pro") {
		t.Fatal("confirmed paused whitelist model must not be selected")
	}
	if !a.IsSchedulableForModelWithContext(ctx, "gemini-flash") {
		t.Fatal("healthy model must remain schedulable")
	}
	if !a.IsSchedulableForModelWithContext(ctx, "alias") {
		t.Fatal("non-identity mapping must retain existing eligibility")
	}
}

func TestWhitelistScopeDeleteThenReaddInvalidatesOldResult(t *testing.T) {
	original := &Account{Platform: PlatformGemini, Type: AccountTypeAPIKey, Credentials: map[string]any{"model_mapping": map[string]any{"one": "one", "two": "two"}},
		Extra: map[string]any{ScheduledWhitelistExtraKey: ScheduledWhitelistState{ScopeRevision: "original", Paused: map[string]WhitelistTestPause{"one": {PlanID: 1}, "two": {PlanID: 1}}}}}
	next := &Account{Platform: original.Platform, Type: original.Type, Credentials: map[string]any{"model_mapping": map[string]any{"two": "two"}}, Extra: map[string]any{}}
	state := ReconcileScheduledWhitelistState(original, next)
	if state.ScopeRevision == "original" || len(state.Paused) != 1 || state.Paused["two"].PlanID != 1 {
		t.Fatalf("unexpected state: %+v", state)
	}
	next.Extra[ScheduledWhitelistExtraKey] = state
	again := &Account{Platform: original.Platform, Type: original.Type, Credentials: original.Credentials, Extra: map[string]any{}}
	newState := ReconcileScheduledWhitelistState(next, again)
	if newState.ScopeRevision == state.ScopeRevision || newState.ScopeRevision == "original" || newState.Paused["one"].PlanID != 0 {
		t.Fatalf("readded target inherited old pause: %+v", newState)
	}
	changed := &Account{Platform: original.Platform, Type: original.Type, Credentials: map[string]any{"model_mapping": original.Credentials["model_mapping"], "api_key": "synthetic-new"}}
	if state := ReconcileScheduledWhitelistState(original, changed); len(state.Paused) != 0 {
		t.Fatal("new credentials must not inherit old pauses")
	}
}

func newWhitelistRequest(t *testing.T, a *Account, model, auth string) (*whitelistProbeGuard, *http.Request) {
	t.Helper()
	guard := &whitelistProbeGuard{actual: a, target: "one", proof: WhitelistConnectionProof(a)}
	ctx := context.WithValue(context.Background(), whitelistProbeGuardKey{}, guard)
	req, err := http.NewRequestWithContext(ctx, "POST", "https://example.invalid/v1/chat/completions", strings.NewReader(`{"model":"`+model+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+auth)
	return guard, req
}
func TestWhitelistProbeObservesOnlyActualTarget(t *testing.T) {
	a := &Account{ID: 7, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "synthetic-key"}}
	g, req := newWhitelistRequest(t, a, "one", "synthetic-key")
	if err := ValidateWhitelistTestRequest(req, 7, ""); err != nil {
		t.Fatal(err)
	}
	resp := &http.Response{StatusCode: 503, Request: req, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"model_not_found"}}`))}
	ObserveWhitelistTestResponse(req, resp, 7, "")
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !g.httpObserved || !g.confirmedFailure() || g.actualWireProof() == "" || g.proofInvalid || g.wireModel != "one" {
		t.Fatal("valid actual upstream response not confirmed")
	}
	g, different := newWhitelistRequest(t, a, "other", "synthetic-key")
	if err := ValidateWhitelistTestRequest(different, 7, ""); err == nil || !g.proofInvalid || g.wireModel != "other" {
		t.Fatal("changed upstream model was not rejected before sending")
	}
}
func TestWhitelistProbeRejectsChangedActualCredentialAndMissingProxy(t *testing.T) {
	a := &Account{ID: 7, Type: AccountTypeOAuth, Credentials: map[string]any{"access_token": "synthetic-saved-token"}}
	_, req := newWhitelistRequest(t, a, "one", "synthetic-cached-token")
	if err := ValidateWhitelistTestRequest(req, 7, ""); err == nil {
		t.Fatal("wrong token must not send")
	}
	id := int64(123)
	a.ProxyID = &id
	_, req = newWhitelistRequest(t, a, "one", "synthetic-saved-token")
	if err := ValidateWhitelistTestRequest(req, 7, ""); err == nil {
		t.Fatal("missing proxy must not send directly")
	}
}
func TestWhitelistProbeConfirmedFailureExcludesCredentialAndConfiguration(t *testing.T) {
	a := &Account{ID: 7, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "synthetic-key"}}
	cases := []struct {
		status int
		body   string
		want   bool
	}{
		{401, `{"error":{"code":"invalid_api_key"}}`, false},
		{403, `{"error":{"code":"model_not_found"}}`, false},
		{500, `{"error":{"code":"permission_denied"}}`, false},
		{503, `{"error":{"type":"invalid_request_error"}}`, false},
		{400, `{"error":{"code":"bad_request"}}`, false},
		{404, `{"error":{"code":"model_not_found"}}`, true},
		{404, "wrong endpoint", false},
		{429, `{"error":{"code":"rate_limit_exceeded"}}`, true},
		{503, "provider unavailable", false},
		{429, "unknown", false},
		{503, `{"error":{"code":"model_not_found"}`, false},
	}
	for _, tc := range cases {
		g, req := newWhitelistRequest(t, a, "one", "synthetic-key")
		if err := ValidateWhitelistTestRequest(req, 7, ""); err != nil {
			t.Fatal(err)
		}
		resp := &http.Response{StatusCode: tc.status, Request: req, Body: io.NopCloser(strings.NewReader(tc.body))}
		ObserveWhitelistTestResponse(req, resp, 7, "")
		_, _ = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if g.confirmedFailure() != tc.want {
			t.Fatalf("HTTP %d classification got %v want %v", tc.status, g.confirmedFailure(), tc.want)
		}
	}
}
func TestWhitelistProbeConnectionFieldsAndTextEligibility(t *testing.T) {
	creds := map[string]any{"model_mapping": map[string]any{"one": "one", "model-embedding": "model-embedding", "model-audio": "model-audio", "model-realtime": "model-realtime", "model-image": "model-image", "whisper-1": "whisper-1"}}
	a := &Account{Type: AccountTypeAPIKey, Platform: PlatformOpenAI, Credentials: creds, Extra: map[string]any{}}
	if models := WhitelistTextTestModels(a); len(models) != 1 || models[0] != "one" {
		t.Fatalf("unexpected target scope %v", models)
	}
	proof := WhitelistConnectionProof(a)
	a.Extra["openai_responses_mode"] = "force"
	if WhitelistConnectionProof(a) == proof {
		t.Fatal("protocol mode not tied to proof")
	}
	proof = WhitelistConnectionProof(a)
	a.Extra["anthropic_apikey_auth_scheme"] = "bearer"
	if WhitelistConnectionProof(a) == proof {
		t.Fatal("auth scheme not tied to proof")
	}
	agent := &Account{Type: AccountTypeOAuth, Platform: PlatformOpenAI, Credentials: map[string]any{"model_mapping": creds["model_mapping"], openAIAuthModeCredentialKey: OpenAIAuthModeAgentIdentity}}
	if len(WhitelistTextTestModels(agent)) != 0 {
		t.Fatal("unverifiable dynamic identity must be skipped before probe")
	}
}

func TestWhitelistSaveSameProxyPreservesPausedModel(t *testing.T) {
	proxyID := int64(5)
	old := &Account{Platform: PlatformGemini, Type: AccountTypeAPIKey, ProxyID: &proxyID, Proxy: &Proxy{ID: proxyID, Host: "example.invalid", Port: 80},
		Credentials: map[string]any{"model_mapping": map[string]any{"one": "one"}}, Extra: map[string]any{ScheduledWhitelistExtraKey: ScheduledWhitelistState{ScopeRevision: "old", Paused: map[string]WhitelistTestPause{"one": {PlanID: 1}}}}}
	next := *old
	next.Proxy = nil // ordinary Save clears the already loaded relation when proxy_id is submitted
	state := ReconcileScheduledWhitelistState(old, &next)
	if state.ScopeRevision != "old" || state.Paused["one"].PlanID != 1 {
		t.Fatal("saving the same configured proxy released paused model")
	}
}
func TestWhitelistWireProofBindsActualEndpointAndRejectsIncompleteBody(t *testing.T) {
	account := &Account{Type: AccountTypeAPIKey, ID: 7, Credentials: map[string]any{"api_key": "synthetic-key"}}
	probe := func(path string, readAll bool) (string, bool) {
		guard, req := newWhitelistRequest(t, account, "one", "synthetic-key")
		req.URL.Path = path
		if err := ValidateWhitelistTestRequest(req, 7, ""); err != nil {
			t.Fatal(err)
		}
		resp := &http.Response{StatusCode: 503, Request: req, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"model_not_found"}}`))}
		ObserveWhitelistTestResponse(req, resp, 7, "")
		if readAll {
			_, _ = io.ReadAll(resp.Body)
		} else {
			buf := make([]byte, 5)
			_, _ = resp.Body.Read(buf)
		}
		_ = resp.Body.Close()
		return guard.actualWireProof(), guard.confirmedFailure()
	}
	a, ok := probe("/v1/chat/completions", true)
	if !ok || a == "" {
		t.Fatal("expected actual chat endpoint proof")
	}
	b, ok := probe("/v1/responses", true)
	if !ok || b == "" || b == a {
		t.Fatal("different endpoints must have different proofs")
	}
	if _, verified := probe("/v1/responses", false); verified {
		t.Fatal("partial response must not count as failure")
	}
}

func TestScheduledWhitelistScopedResponseDoesNotExposeManagedState(t *testing.T) {
	original := &Account{ID: 1, Extra: map[string]any{ScheduledWhitelistExtraKey: map[string]any{"scope_revision": "hidden", "paused": map[string]any{"a": true}}, "other": "keep"}}
	restricted := adminaccess.WithPrincipal(context.Background(), &adminaccess.Principal{Policy: adminaccess.Policy{FullAccess: false}})
	got := StandardAccountResponse(restricted, original)
	if _, ok := got.Extra[ScheduledWhitelistExtraKey]; ok {
		t.Fatal("restricted response exposed managed state")
	}
	if got.Extra["other"] != "keep" {
		t.Fatal("unrelated response state lost")
	}
	for _, ctx := range []context.Context{
		adminaccess.WithPrincipal(context.Background(), &adminaccess.Principal{Policy: adminaccess.Policy{FullAccess: true}}),
		WithSingleScheduledPlans(context.Background()),
	} {
		if _, ok := StandardAccountResponse(ctx, original).Extra[ScheduledWhitelistExtraKey]; ok {
			t.Fatal("management key response exposed managed state")
		}
	}
	if _, ok := StandardAccountResponse(context.Background(), original).Extra[ScheduledWhitelistExtraKey]; !ok {
		t.Fatal("admin login lost legitimate state")
	}
	if _, ok := original.Extra[ScheduledWhitelistExtraKey]; !ok {
		t.Fatal("response filtering mutated scheduler model")
	}
}

func TestWhitelistEmptyCompactDefaultsDoNotChangeRegularConnection(t *testing.T) {
	old := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{
		"api_key": "synthetic-key", "model_mapping": map[string]any{"one": "one"},
	}, Extra: map[string]any{ScheduledWhitelistExtraKey: ScheduledWhitelistState{
		ScopeRevision: "unchanged", Paused: map[string]WhitelistTestPause{"one": {PlanID: 5}},
	}}}
	next := *old
	next.Credentials = map[string]any{"api_key": "synthetic-key", "model_mapping": old.Credentials["model_mapping"],
		"compact_model_mapping": map[string]any{}, "compact_model_mapping_order": []any{}}
	if WhitelistConnectionIdentity(old) != WhitelistConnectionIdentity(&next) ||
		WhitelistConnectionProof(old) != WhitelistConnectionProof(&next) {
		t.Fatal("adding empty Compact defaults changes ordinary text identity")
	}
	state := ReconcileScheduledWhitelistState(old, &next)
	if state.ScopeRevision != "unchanged" || state.Paused["one"].PlanID != 5 {
		t.Fatal("ordinary edit unnecessarily released a confirmed pause")
	}
}

func TestStrictWhitelistDoesNotStartUnverifiablePluginRoute(t *testing.T) {
	manager := &PluginManager{}
	// Match every OpenAI OAuth account. A nil runtime also proves the new
	// rejection is issued before any plugin lifecycle or RPC operation.
	manager.route.Store(&pluginRoute{rolloutPercent: 100, unavailable: "fixture"})
	a := &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth, ID: 7, Credentials: map[string]any{"access_token": "synthetic-token"}}
	_, req := newWhitelistRequest(t, a, "one", "synthetic-token")
	resp, handled, err := manager.RoundTripOpenAIOAuth(req.Context(), req, "", a)
	if resp != nil || !handled || err == nil || !strings.Contains(err.Error(), "未发起白名单测试") {
		t.Fatal("strict probe did not reject matched unverifiable plugin")
	}
	_, handled, err = manager.RoundTripOpenAIOAuth(context.Background(), req.WithContext(context.Background()), "", a)
	if !handled || err == nil || strings.Contains(err.Error(), "未发起白名单测试") {
		t.Fatal("ordinary/plugin routing behavior changed")
	}
}
