//go:build !red_old

package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/stretchr/testify/require"
)

func TestUpstreamRequestIDFromHeaders_AutomaticRelayIdentification(t *testing.T) {
	account := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://relay.example/v1"}}
	h := http.Header{}
	h.Set("X-Client-Request-ID", "sub2api-client")
	h.Set("X-Request-ID", "deeper-request")
	require.Equal(t, "sub2api-client", UpstreamRequestIDFromHeaders(account, h))
	require.Empty(t, UpstreamRequestIDFromHeaders(nil, h))

	h.Del("X-Client-Request-ID")
	h.Set("X-Oneapi-Request-Id", "oneapi-1")
	require.Equal(t, "oneapi-1", UpstreamRequestIDFromHeaders(account, h))

	h.Set("X-Client-Request-ID", "sub2api-client")
	require.Empty(t, UpstreamRequestIDFromHeaders(account, h))
	account.Extra = map[string]any{UpstreamNewAPIManualExtraKey: true}
	require.Equal(t, "oneapi-1", UpstreamRequestIDFromHeaders(account, h))
	account.Extra = map[string]any{UpstreamBillingProbeExtraKey: map[string]any{
		"status": UpstreamBillingProbeStatusOK, "data": map[string]any{"object": "sub2api.key_billing", "billing_scope": "token"},
	}}
	require.Equal(t, "sub2api-client", UpstreamRequestIDFromHeaders(account, h))

	// Protocol platform does not establish the direct site's identity.
	account.Extra = nil
	h.Del("X-Client-Request-ID")
	h.Del("X-Oneapi-Request-Id")
	require.Empty(t, UpstreamRequestIDFromHeaders(account, h))
	account.Credentials["base_url"] = "https://api.openai.com/v1"
	h.Set("X-Client-Request-ID", "echoed-client-id")
	require.Equal(t, "deeper-request", UpstreamRequestIDFromHeaders(account, h))
}

func TestUpstreamRequestIDFromHeaders_ReadsOnlyConfiguredHeader(t *testing.T) {
	account := &Account{
		Platform: PlatformOpenAI,
		Extra:    map[string]any{AccountExtraUpstreamRequestIDHeader: " x-oneapi-request-id "},
	}
	h := http.Header{}
	h.Set("X-Request-ID", "passthrough-from-real-upstream")
	require.Equal(t, "", UpstreamRequestIDFromHeaders(account, h))

	h.Set("X-Oneapi-Request-Id", " oneapi-2 ")
	require.Equal(t, "oneapi-2", UpstreamRequestIDFromHeaders(account, h))
	require.Equal(t, "", UpstreamRequestIDFromHeaders(account, nil))

	official := &Account{Platform: PlatformAnthropic, Extra: map[string]any{AccountExtraUpstreamRequestIDHeader: "request-id"}}
	only := http.Header{}
	only.Set("Request-Id", "req_official")
	require.Equal(t, "req_official", UpstreamRequestIDFromHeaders(official, only))
}

func TestUsageUpstreamRequestIDPtr(t *testing.T) {
	account := &Account{Extra: map[string]any{AccountExtraUpstreamRequestIDHeader: "X-Request-ID"}}
	h := http.Header{}
	h.Set("X-Request-ID", strings.Repeat("a", 200))
	ctx := context.Background()
	require.Nil(t, usageUpstreamRequestIDPtr(ctx, nil, account, h, true, true))
	require.Nil(t, usageUpstreamRequestIDPtr(ctx, nil, account, http.Header{}, false, true))
	require.Nil(t, usageUpstreamRequestIDPtr(ctx, nil, nil, h, false, true))
	require.Nil(t, usageUpstreamRequestIDPtr(ctx, nil, &Account{}, h, false, true))
	require.Nil(t, usageUpstreamRequestIDPtr(ctx, nil, account, h, false, true), "a truncated ID could match another bill")

	h.Set("X-Request-ID", strings.Repeat("字", 128))
	require.Equal(t, strings.Repeat("字", 128), *usageUpstreamRequestIDPtr(ctx, nil, account, h, false, true))
	h.Set("X-Request-ID", "first")
	h.Add("X-Request-ID", "second")
	require.Nil(t, usageUpstreamRequestIDPtr(ctx, nil, account, h, false, true))
	h.Set("X-Request-ID", "first")
	h.Add("X-Request-ID", "first")
	require.Equal(t, "first", *usageUpstreamRequestIDPtr(ctx, nil, account, h, false, true))
}

type upstreamRequestIDDetectionRepoStub struct {
	AccountRepository
	state map[string]any
	calls int
}

func (r *upstreamRequestIDDetectionRepoStub) SaveUpstreamRequestIDDetection(_ context.Context, _ *Account, next map[string]any) (map[string]any, error) {
	r.state = next
	r.calls++
	return next, nil
}

func TestUpstreamRequestIDDetectionStopsAfterAmbiguityAndRechecksManual(t *testing.T) {
	ctx := context.Background()
	repo := &upstreamRequestIDDetectionRepoStub{}
	account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://relay.example"}}
	h := http.Header{}
	h.Set(sub2APIRequestIDHeader, "sub2api-1")
	h.Set(newAPIRequestIDHeader, "newapi-1")
	require.Nil(t, usageUpstreamRequestIDPtr(ctx, repo, account, h, false, true))
	require.Equal(t, "multiple_headers", repo.state["warning"])
	account.Extra = map[string]any{AccountExtraUpstreamRequestIDDetection: repo.state}
	h.Del(sub2APIRequestIDHeader)
	require.Nil(t, usageUpstreamRequestIDPtr(ctx, repo, account, h, false, true))
	require.Equal(t, 1, repo.calls, "a terminal ambiguity must not re-train on later responses")

	account.Extra[AccountExtraUpstreamRequestIDHeader] = "X-Request-ID"
	account.Extra[AccountExtraUpstreamRequestIDDetection] = NewPendingUpstreamRequestIDDetection()
	h.Set("X-Request-ID", "manual-1")
	require.Equal(t, "manual-1", *usageUpstreamRequestIDPtr(ctx, repo, account, h, false, true))
	require.Equal(t, "manual_mismatch", repo.state["warning"])
	require.Equal(t, newAPIRequestIDHeader, repo.state["observed_header"])
	require.Equal(t, 2, repo.calls)
	account.Extra[AccountExtraUpstreamRequestIDDetection] = repo.state
	h.Set("X-Request-ID", "manual-2")
	require.Equal(t, "manual-2", *usageUpstreamRequestIDPtr(ctx, repo, account, h, false, true))
	require.Equal(t, 2, repo.calls)
	require.Nil(t, usageUpstreamRequestIDPtr(ctx, repo, account, h, true, true))
	require.Equal(t, 2, repo.calls)
}

func TestValidateUpstreamRequestIDHeaderExtra(t *testing.T) {
	require.NoError(t, ValidateUpstreamRequestIDHeaderExtra(nil))
	require.NoError(t, ValidateUpstreamRequestIDHeaderExtra(map[string]any{}))

	blank := map[string]any{AccountExtraUpstreamRequestIDHeader: "   "}
	require.NoError(t, ValidateUpstreamRequestIDHeaderExtra(blank))
	_, present := blank[AccountExtraUpstreamRequestIDHeader]
	require.False(t, present, "blank header name must be removed")

	valid := map[string]any{AccountExtraUpstreamRequestIDHeader: " X-Oneapi-Request-Id "}
	require.NoError(t, ValidateUpstreamRequestIDHeaderExtra(valid))
	require.Equal(t, "X-Oneapi-Request-Id", valid[AccountExtraUpstreamRequestIDHeader])

	require.Error(t, ValidateUpstreamRequestIDHeaderExtra(map[string]any{AccountExtraUpstreamRequestIDHeader: 1}))
	require.Error(t, ValidateUpstreamRequestIDHeaderExtra(map[string]any{AccountExtraUpstreamRequestIDHeader: "X Request Id"}))
	require.Error(t, ValidateUpstreamRequestIDHeaderExtra(map[string]any{AccountExtraUpstreamRequestIDHeader: "X-Request-Id:"}))
	require.Error(t, ValidateUpstreamRequestIDHeaderExtra(map[string]any{AccountExtraUpstreamRequestIDHeader: strings.Repeat("x", 65)}))
}

func TestOpenAIGatewayRecordUsageDetectsUpstreamIDOnce(t *testing.T) {
	usageRepo := &openAIRecordUsageLogRepoStub{}
	billingRepo := &openAIRecordUsageBillingRepoStub{result: &UsageBillingApplyResult{Applied: true}}
	svc := newOpenAIRecordUsageServiceWithBillingRepoForTest(usageRepo, billingRepo, &openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{}, nil)
	detectionRepo := &upstreamRequestIDDetectionRepoStub{}
	svc.accountRepo = detectionRepo
	account := &Account{ID: 30049, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://relay.example/v1"}, Extra: map[string]any{}}
	ctx := context.WithValue(context.Background(), ctxkey.ClientRequestID, "main-bill")
	record := func(headers http.Header, want string) {
		t.Helper()
		err := svc.RecordUsage(ctx, &OpenAIRecordUsageInput{
			Result: &OpenAIForwardResult{RequestID: "deeper-request", UpstreamHeaders: headers, Usage: OpenAIUsage{InputTokens: 8, OutputTokens: 4}, Model: "gpt-5.1", Duration: time.Second},
			APIKey: &APIKey{ID: 10049}, User: &User{ID: 20049}, Account: account,
		})
		require.NoError(t, err)
		if want == "" {
			require.Nil(t, usageRepo.lastLog.UpstreamRequestID)
		} else {
			require.NotNil(t, usageRepo.lastLog.UpstreamRequestID)
			require.Equal(t, want, *usageRepo.lastLog.UpstreamRequestID)
		}
		require.Equal(t, "client:main-bill", usageRepo.lastLog.RequestID)
		// The next selected account consumes the committed observation snapshot.
		account.Extra[AccountExtraUpstreamRequestIDDetection] = detectionRepo.state
	}
	headers := http.Header{}
	headers.Set(sub2APIRequestIDHeader, "first")
	headers.Set("X-Request-ID", "deeper-request")
	record(headers, "first")
	require.Equal(t, 1, detectionRepo.calls)

	headers.Set(sub2APIRequestIDHeader, "second")
	headers.Set(newAPIRequestIDHeader, "deeper-newapi")
	record(headers, "second")
	require.Equal(t, 1, detectionRepo.calls, "no repeated identification after the first bill")

	headers.Del(sub2APIRequestIDHeader)
	record(headers, "")
	require.Equal(t, 2, detectionRepo.calls, "record the first missing-header warning only")
	require.Equal(t, "missing_header", detectionRepo.state["warning"])
	record(headers, "")
	require.Equal(t, 2, detectionRepo.calls)
	headers.Set(sub2APIRequestIDHeader, "fourth")
	record(headers, "fourth")
	require.Equal(t, 2, detectionRepo.calls)
}

func TestUpstreamRequestIDUsesActualRelayAndOfficialHeaders(t *testing.T) {
	account := &Account{Platform: PlatformAnthropic, Type: AccountTypeOAuth, Extra: map[string]any{
		"custom_base_url_enabled": true, "custom_base_url": "https://relay.example",
	}}
	h := http.Header{}
	h.Set("Request-Id", "deeper")
	h.Set(sub2APIRequestIDHeader, "relay")
	require.Equal(t, "relay", UpstreamRequestIDFromHeaders(account, h))
	account.Extra["custom_base_url_enabled"] = false
	require.Equal(t, "deeper", UpstreamRequestIDFromHeaders(account, h))

	bedrock := &Account{Platform: PlatformAnthropic, Type: AccountTypeBedrock}
	h = http.Header{}
	h.Set("X-Amzn-Requestid", "native")
	h.Set("X-Request-ID", "different")
	require.Equal(t, "native", UpstreamRequestIDFromHeaders(bedrock, h))

	grok := &Account{Platform: PlatformGrok, Type: AccountTypeAPIKey}
	h = http.Header{}
	h.Set("X-Request-ID", "grok-id")
	require.Equal(t, "grok-id", UpstreamRequestIDFromHeaders(grok, h))
}

func TestGrokStandaloneSearchPreservesUpstreamResponseHeaders(t *testing.T) {
	headers := http.Header{}
	headers.Set("Xai-Request-Id", "search-upstream")
	body := `{"output":[]}`
	upstream := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK, Header: headers, Body: io.NopCloser(strings.NewReader(body)),
	}}
	svc := &GatewayService{httpUpstream: upstream}
	account := &Account{Platform: PlatformGrok, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "fixture", "base_url": "https://api.x.ai/v1"}}
	result, responseHeaders, err := svc.DoGrokNativeResponsesJSON(context.Background(), account, []byte(`{"model":"grok-4","input":"fixture"}`))
	require.NoError(t, err)
	require.Equal(t, body, string(result))
	require.Equal(t, "search-upstream", UpstreamRequestIDFromHeaders(account, responseHeaders))
	require.Len(t, upstream.requests, 1)
}
