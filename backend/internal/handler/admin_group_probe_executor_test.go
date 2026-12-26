//go:build unit

package handler

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type groupProbeIntegrationUpstream struct {
	service.HTTPUpstream
	t                  *testing.T
	calls              []int64
	models             []string
	probeContext       []bool
	blocked            []int64
	unprovableAccount  int64
	failAll            bool
	incompleteResponse bool
}

func (u *groupProbeIntegrationUpstream) Do(req *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	u.t.Helper()
	// The fake transport is also the physical dispatch boundary. Exercise the
	// production tracing function on the real request built by Forward, not a
	// fabricated handler result. The repository test separately covers the
	// actual shared RoundTrip hook.
	if accountID == u.unprovableAccount {
		req.GetBody = nil
	}
	finish, err := service.BeginGroupProbeHTTPAttempt(req, "")
	if err != nil {
		u.blocked = append(u.blocked, accountID)
		return nil, err
	}
	body, err := io.ReadAll(req.Body)
	require.NoError(u.t, err)
	model := gjson.GetBytes(body, "model").String()
	u.calls = append(u.calls, accountID)
	u.models = append(u.models, model)
	isProbe := service.GroupProbeTraceFromContext(req.Context()) != nil
	u.probeContext = append(u.probeContext, isProbe)
	if isProbe {
		require.Nil(u.t, req.Context().Value(ctxkey.UserID), "administrator is not a customer subject")
		require.NotContains(u.t, req.Header.Get("Authorization"), "client-token")
		require.Empty(u.t, req.Header.Get("Cookie"))
	}
	var status int
	var payload string
	switch {
	case accountID == 1 || u.failAll:
		status = http.StatusBadRequest
		payload = `{"error":{"code":"unsupported_parameter","type":"invalid_request_error","param":"","message":"The available upstream route does not support a requested input or tool capability."}}`
	default:
		status = http.StatusOK
		payload = fmt.Sprintf(`{"id":"resp_probe_ok","object":"response","model":%q,"status":"completed","output":[{"type":"message","id":"msg_ok","role":"assistant","status":"completed","content":[{"type":"output_text","text":"hi"}]}],"usage":{"input_tokens":2,"output_tokens":2,"total_tokens":4}}`, model)
	}
	if u.incompleteResponse && status == http.StatusOK {
		payload = strings.Replace(payload, `"status":"completed"`, `"status":"incomplete"`, 1)
	}
	resp := &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(payload))}
	finish(resp, nil)
	return resp, nil
}

type groupProbeHealthRepo struct {
	openAIImagesFailoverAccountRepo
	lastUsed map[int64]time.Time
}

func (r *groupProbeHealthRepo) BatchUpdateLastUsed(_ context.Context, updates map[int64]time.Time) error {
	r.lastUsed = updates
	return nil
}

type groupProbeHealthCounter struct{ resets []int64 }

func (c *groupProbeHealthCounter) IncrementOpenAI403Count(context.Context, int64, int) (int64, error) {
	return 1, nil
}
func (c *groupProbeHealthCounter) ResetOpenAI403Count(_ context.Context, id int64) error {
	c.resets = append(c.resets, id)
	return nil
}

type groupProbeExecutorFixture struct {
	handler    *OpenAIGatewayHandler
	gateway    *GatewayHandler
	group      *service.Group
	upstream   *groupProbeIntegrationUpstream
	usage      *openAIWSUsageHandlerUsageLogRepoStub
	billing    *compatStreamUsageBillingRepo
	cache      *preOutputRecoveryBillingCache
	health     *groupProbeHealthCounter
	repo       *groupProbeHealthRepo
	deferred   *service.DeferredService
	moderation *contentModerationHandlerTestRepo
}

func newGroupProbeExecutorFixture(t *testing.T, auditActive, retrySame bool) *groupProbeExecutorFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	accounts := routeCapabilityTestAccounts(2)
	accounts[0].Credentials["model_mapping"] = map[string]any{"gpt-5.1": "gpt-5.1"}
	accounts[1].Credentials["model_mapping"] = map[string]any{"gpt-5.1": "gpt-4o"}
	if retrySame {
		accounts[0].Credentials["pool_mode_retry_status_codes"] = []any{float64(http.StatusBadRequest)}
		accounts[0].Credentials["pool_mode_retry_count"] = float64(1)
	}
	repo := &groupProbeHealthRepo{openAIImagesFailoverAccountRepo: openAIImagesFailoverAccountRepo{accounts: accounts}}
	group := &service.Group{ID: 3131, Name: "group", Platform: service.PlatformOpenAI, Status: service.StatusActive, Hydrated: true, RateMultiplier: 1}
	upstream := &groupProbeIntegrationUpstream{t: t}
	cfg := &config.Config{RunMode: config.RunModeStandard}
	cfg.Default.RateMultiplier = 1
	cfg.Gateway.MaxAccountSwitches = 4
	usage := &openAIWSUsageHandlerUsageLogRepoStub{created: make(chan *service.UsageLog, 4)}
	billing := &compatStreamUsageBillingRepo{}
	cache := &preOutputRecoveryBillingCache{newHandlerInflightCache(100)}
	billingCache := service.NewBillingCacheService(cache, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingCache.Stop)
	health := &groupProbeHealthCounter{}
	rateLimit := service.NewRateLimitService(repo, nil, cfg, nil, nil)
	rateLimit.SetOpenAI403CounterCache(health)
	wheel, err := service.NewTimingWheelService()
	require.NoError(t, err)
	t.Cleanup(wheel.Stop)
	deferred := service.NewDeferredService(repo, wheel, time.Hour)
	gateway := service.NewOpenAIGatewayService(repo, usage, billing, nil, nil, nil, nil, cfg, nil, nil,
		service.NewBillingService(cfg, nil), rateLimit, billingCache, upstream, deferred,
		nil, nil, nil, nil, nil, nil, nil)
	h := NewOpenAIGatewayHandler(gateway, service.NewConcurrencyService(nil), billingCache,
		service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg), nil, nil, nil, nil, cfg)
	moderation := &contentModerationHandlerTestRepo{}
	rawCfg := `{"enabled":false,"mode":"off","all_groups":true}`
	if auditActive {
		rawCfg = `{"enabled":true,"mode":"pre_block","all_groups":true,"base_url":"https://audit.example.invalid","model":"synthetic","api_keys":["synthetic-test-key"],"sample_rate":100}`
	}
	h.contentModerationService = service.NewContentModerationService(&contentModerationHandlerSettingRepo{values: map[string]string{
		service.SettingKeyRiskControlEnabled: "true", service.SettingKeyContentModerationConfig: rawCfg,
	}}, moderation, nil, nil, nil, nil, nil, nil)
	return &groupProbeExecutorFixture{handler: h, gateway: &GatewayHandler{}, group: group, upstream: upstream, usage: usage, billing: billing, cache: cache, health: health, repo: repo, deferred: deferred, moderation: moderation}
}

func (f *groupProbeExecutorFixture) execute(ctx context.Context, emit func(service.GroupProbeAttempt)) string {
	execute := NewGroupProbeExecutor(f.gateway, f.handler, func(*service.Group, bool) gin.HandlerFunc { return func(c *gin.Context) { c.Next() } })
	return execute(ctx, f.group, 42, "gpt-5.1", groupProbeResponses, emit).Status
}

func TestGroupProbeExecutorAdmitsDifferentTargetsInParallel(t *testing.T) {
	for _, scenario := range []struct {
		name string
	}{
		{name: "different_group"},
		{name: "different_protocol"},
		{name: "different_model"},
		{name: "same_target_rejected"},
		{name: "different_admin"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			f := newGroupProbeExecutorFixture(t, false, false)
			firstGroup, secondGroup := *f.group, *f.group
			firstProtocol, secondProtocol := groupProbeResponses, groupProbeResponses
			secondAdminID := int64(42)
			secondModel := "gpt-5.1"
			switch scenario.name {
			case "different_group":
				secondGroup.ID++
			case "different_protocol":
				firstGroup.Platform = service.PlatformComposite
				secondGroup.Platform = service.PlatformComposite
				secondProtocol = groupProbeChat
			case "different_model":
				secondModel = "gpt-5.2"
			case "same_target_rejected":
				firstProtocol = ""
			case "different_admin":
				secondAdminID++
			}

			firstEntered := make(chan struct{})
			releaseFirst := make(chan struct{})
			firstDone := make(chan struct{})
			policyCalls := 0
			execute := NewGroupProbeExecutor(f.gateway, f.handler, func(*service.Group, bool) gin.HandlerFunc {
				policyCalls++
				if policyCalls == 1 {
					close(firstEntered)
					<-releaseFirst
				}
				return func(c *gin.Context) { c.AbortWithStatus(http.StatusBadRequest) }
			})
			emit := func(service.GroupProbeAttempt) {}
			go func() {
				defer close(firstDone)
				execute(context.Background(), &firstGroup, 42, "gpt-5.1", firstProtocol, emit)
			}()
			released := false
			finishFirst := func() {
				if !released {
					close(releaseFirst)
					released = true
				}
				<-firstDone
			}
			defer finishFirst()
			select {
			case <-firstEntered:
			case <-firstDone:
				t.Fatal("first probe returned before entering the route policy")
			case <-time.After(5 * time.Second):
				t.Fatal("first probe did not enter the route policy")
			}

			second := execute(context.Background(), &secondGroup, secondAdminID, secondModel, secondProtocol, emit)
			if scenario.name == "same_target_rejected" {
				require.Equal(t, "not_applicable", second.Status)
				require.Equal(t, 1, policyCalls, "the duplicate probe entered the route policy")
				finishFirst()
				execute(context.Background(), &secondGroup, secondAdminID, secondModel, secondProtocol, emit)
				require.Equal(t, 2, policyCalls, "the same target was not admitted after the first probe finished")
				return
			}
			require.Equal(t, 2, policyCalls, "the second probe did not enter the route policy while the first was active")
		})
	}
}

func TestGroupProbeExecutorUsesRealGatewaySwitchAndLeavesBillingUntouched(t *testing.T) {
	for _, retrySame := range []bool{false, true} {
		t.Run(fmt.Sprintf("same_account_retry=%t", retrySame), func(t *testing.T) {
			adminFixture := newGroupProbeExecutorFixture(t, false, retrySame)
			// An actual admin credential is not copied into the internal
			// request's customer identity or forwarding headers.
			ctx := context.WithValue(context.Background(), ctxkey.UserID, int64(42))
			latest := map[int]service.GroupProbeAttempt{}
			status := adminFixture.execute(ctx, func(row service.GroupProbeAttempt) { latest[row.Sequence] = row })
			require.Equal(t, "switch_success", status)
			wantCalls := []int64{1, 2}
			wantModels := []string{"gpt-5.1", "gpt-4o"}
			if retrySame {
				wantCalls = []int64{1, 1, 2}
				wantModels = []string{"gpt-5.1", "gpt-5.1", "gpt-4o"}
			}
			require.Equal(t, wantCalls, adminFixture.upstream.calls)
			require.Equal(t, wantModels, adminFixture.upstream.models)
			require.Len(t, latest, len(wantCalls))
			require.Equal(t, "failed", latest[1].Status)
			require.Equal(t, "success", latest[len(wantCalls)].Status)
			require.Equal(t, "switch", latest[len(wantCalls)].Action)
			require.Equal(t, "gpt-4o", latest[len(wantCalls)].UpstreamModel)
			if retrySame {
				require.Equal(t, "retry", latest[2].Action)
			}
			require.Empty(t, adminFixture.billing.commands)
			require.Empty(t, adminFixture.usage.created)
			require.Empty(t, adminFixture.moderation.logSnapshot())
			require.Equal(t, []int64{2}, adminFixture.health.resets)
			adminFixture.deferred.Stop()
			require.Contains(t, adminFixture.repo.lastUsed, int64(2))
			require.NotContains(t, adminFixture.repo.lastUsed, int64(1))

			// Control through the original real customer HTTP handler: same
			// actual scheduling, same actual mapped wire model, but customer
			// authentication/usage/settlement remains in force.
			customer := newGroupProbeExecutorFixture(t, false, retrySame)
			c, rec := newOpenAIResponsesFailoverTestContext(t, nil)
			key, ok := middleware.GetAPIKeyFromContext(c)
			require.True(t, ok)
			key.UserID = key.User.ID
			key.User.Status = service.StatusActive
			key.User.Balance = 100
			key.Group = customer.group
			c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), ctxkey.Group, customer.group))
			customer.handler.Responses(c)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Equal(t, wantCalls, customer.upstream.calls)
			require.Equal(t, wantModels, customer.upstream.models)
			require.Len(t, customer.billing.commands, 1)
			require.Len(t, customer.usage.created, 1)
			require.EqualValues(t, 2, customer.billing.commands[0].AccountID)
			require.Equal(t, []int64{2}, customer.health.resets)
			customer.deferred.Stop()
			require.Contains(t, customer.repo.lastUsed, int64(2))
		})
	}
}

func TestGroupProbeExecutorRejectsApplicableAuditBeforeUpstream(t *testing.T) {
	f := newGroupProbeExecutorFixture(t, true, false)
	status := f.execute(context.Background(), func(service.GroupProbeAttempt) { t.Fatal("audit-denied probe dispatched upstream") })
	require.Equal(t, "not_applicable", status)
	require.Empty(t, f.upstream.calls)
	require.Empty(t, f.billing.commands)
	require.Empty(t, f.usage.created)
	require.Empty(t, f.health.resets)
	require.Empty(t, f.moderation.logSnapshot())
}

func TestGroupProbeExecutorCancellationOverridesBlockedReason(t *testing.T) {
	f := newGroupProbeExecutorFixture(t, false, false)
	t.Cleanup(f.deferred.Stop)
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	execute := NewGroupProbeExecutor(f.gateway, f.handler, func(*service.Group, bool) gin.HandlerFunc {
		return func(c *gin.Context) {
			service.GroupProbeTraceFromContext(c.Request.Context()).RejectDispatch("synthetic local rejection")
			cancel()
			<-c.Request.Context().Done()
			c.AbortWithStatus(http.StatusForbidden)
		}
	})
	result := execute(parent, f.group, 42, "gpt-5.1", "responses", func(service.GroupProbeAttempt) {
		t.Fatal("canceled probe dispatched an upstream attempt")
	})
	require.Equal(t, "incomplete", result.Status)
	require.Contains(t, result.Error, "取消")
	require.Empty(t, f.upstream.calls)
	require.Empty(t, f.billing.commands)
	require.Empty(t, f.usage.created)
}

func TestGroupProbeFallbackAuditKeepsEarlierPhysicalFailure(t *testing.T) {
	f := newGroupProbeExecutorFixture(t, false, false)
	t.Cleanup(f.deferred.Stop)
	fallback := &service.Group{ID: 3142, Name: "actual fallback", Platform: service.PlatformAnthropic, Status: service.StatusActive}
	moderation := service.NewContentModerationService(&contentModerationHandlerSettingRepo{values: map[string]string{
		service.SettingKeyRiskControlEnabled:      "true",
		service.SettingKeyContentModerationConfig: `{"enabled":true,"mode":"pre_block","all_groups":false,"group_ids":[3142],"keyword_blocking_mode":"keyword_only"}`,
	}}, &contentModerationHandlerTestRepo{}, nil, nil, nil, nil, nil, nil)
	t.Cleanup(moderation.Stop)
	trace := service.NewGroupProbeTrace(f.group, "synthetic-fallback-session", nil)
	ctx := service.WithGroupProbeTrace(context.Background(), trace)
	trace.BeginForward(&service.Account{ID: 1, Name: "original account", Platform: service.PlatformOpenAI})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.invalid/v1/responses", strings.NewReader(`{"model":"gpt-5.1","input":"hi"}`))
	require.NoError(t, err)
	resp, err := f.upstream.Do(req, "", 1, 1)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	trace.CompleteForward(1, "gpt-5.1", errors.New("synthetic original failure"))
	before, _ := trace.Snapshot()
	require.Len(t, before, 1)
	require.Equal(t, "failed", before[0].Status)
	trace.SetGroup(fallback)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil).WithContext(ctx)
	actor := gatewayTextActor{group: f.group, groupID: &f.group.ID, probe: &groupProbeRun{trace: trace}}
	// No coordinator is configured: the real legacy-only route must remain
	// usable, and its scope must be checked against the actual fallback group.
	require.False(t, actor.checkProbeDispatchGroup(c, nil, moderation, "gpt-5.1"))
	require.Contains(t, trace.BlockedReason(), "已阻止本次派发")
	require.NotContains(t, trace.BlockedReason(), "未向上游发起请求")
	trace.ConfirmTerminal(false, trace.BlockedReason())
	after, _ := trace.Snapshot()
	require.Equal(t, before, after, "later local rejection must not overwrite an earlier real failed attempt")
	require.Equal(t, []int64{1}, f.upstream.calls)
	require.Empty(t, f.billing.commands)
	require.Empty(t, f.usage.created)
}

func TestGroupProbeExecutorStopsLocalGuardWithoutFalseUpstreamFailure(t *testing.T) {
	for _, blockedAccount := range []int64{1, 2} {
		t.Run(fmt.Sprintf("blocked-account-%d", blockedAccount), func(t *testing.T) {
			f := newGroupProbeExecutorFixture(t, false, false)
			f.upstream.unprovableAccount = blockedAccount
			latest := map[int]service.GroupProbeAttempt{}
			status := f.execute(context.Background(), func(row service.GroupProbeAttempt) { latest[row.Sequence] = row })
			require.Equal(t, "not_applicable", status)
			require.Equal(t, []int64{blockedAccount}, f.upstream.blocked)
			if blockedAccount == 1 {
				require.Empty(t, f.upstream.calls)
				require.Empty(t, latest)
			} else {
				require.Equal(t, []int64{1}, f.upstream.calls)
				require.Len(t, latest, 1)
				require.Equal(t, "failed", latest[1].Status)
			}
			require.Empty(t, f.billing.commands)
			require.Empty(t, f.usage.created)
			require.Empty(t, f.health.resets)
			f.deferred.Stop()
			require.Empty(t, f.repo.lastUsed)
		})
	}
}

func TestGroupProbeExecutorReportsAllRealAttemptsFailed(t *testing.T) {
	f := newGroupProbeExecutorFixture(t, false, false)
	f.upstream.failAll = true
	latest := map[int]service.GroupProbeAttempt{}
	status := f.execute(context.Background(), func(row service.GroupProbeAttempt) { latest[row.Sequence] = row })
	require.Equal(t, "failure", status)
	require.Equal(t, []int64{1, 2}, f.upstream.calls)
	require.Len(t, latest, 2)
	for _, row := range latest {
		require.Equal(t, "failed", row.Status)
	}
	require.Empty(t, f.billing.commands)
	require.Empty(t, f.usage.created)
	require.Empty(t, f.health.resets)
	f.deferred.Stop()
	require.Empty(t, f.repo.lastUsed)
}

func TestGroupProbeExecutorDoesNotDeclareIncompleteTextSuccess(t *testing.T) {
	f := newGroupProbeExecutorFixture(t, false, false)
	f.upstream.incompleteResponse = true
	latest := map[int]service.GroupProbeAttempt{}
	status := f.execute(context.Background(), func(row service.GroupProbeAttempt) {
		require.NotEqual(t, "success", row.Status)
		latest[row.Sequence] = row
	})
	require.Equal(t, "incomplete", status)
	require.Len(t, latest, 2)
	require.Equal(t, "failed", latest[1].Status)
	require.Equal(t, "incomplete", latest[2].Status)
	require.Empty(t, f.billing.commands)
	require.Empty(t, f.usage.created)
}

type groupProbeGeminiUpstream struct {
	service.HTTPUpstream
	t     *testing.T
	paths []string
}

func (u *groupProbeGeminiUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	u.t.Helper()
	require.NotNil(u.t, service.GroupProbeTraceFromContext(req.Context()))
	finish, err := service.BeginGroupProbeHTTPAttempt(req, "")
	require.NoError(u.t, err)
	if strings.HasSuffix(req.URL.Path, ":streamGenerateContent") {
		// Inspect the real builder's replay after the probe guard. The wire
		// representation must still be one gzip member containing JSON.
		require.Equal(u.t, []string{"gzip"}, req.Header.Values("Content-Encoding"))
		require.NotNil(u.t, req.GetBody)
		replay, err := req.GetBody()
		require.NoError(u.t, err)
		wire, err := io.ReadAll(io.LimitReader(replay, (128<<10)+1))
		require.NoError(u.t, replay.Close())
		require.NoError(u.t, err)
		require.LessOrEqual(u.t, len(wire), 128<<10)
		require.Equal(u.t, int64(len(wire)), req.ContentLength)
		src := bytes.NewReader(wire)
		z, err := gzip.NewReader(src)
		require.NoError(u.t, err)
		z.Multistream(false)
		decoded, err := io.ReadAll(io.LimitReader(z, (128<<10)+1))
		require.NoError(u.t, z.Close())
		require.NoError(u.t, err)
		require.LessOrEqual(u.t, len(decoded), 128<<10)
		require.Zero(u.t, src.Len())
		require.True(u.t, gjson.ValidBytes(decoded))
		require.Equal(u.t, "gemini-2.5-flash", gjson.GetBytes(decoded, "model").String())
	}
	u.paths = append(u.paths, req.URL.Path)
	payload := `{"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1}}`
	contentType := "application/json"
	if strings.HasSuffix(req.URL.Path, ":streamGenerateContent") {
		contentType = "text/event-stream"
		payload = "data: {\"response\":" + payload + "}\n\n"
	}
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(payload))}
	finish(resp, nil)
	return resp, nil
}

func TestGroupProbeExecutorUsesNativeGeminiAndAntigravityTextCore(t *testing.T) {
	for _, platform := range []string{service.PlatformGemini, service.PlatformAntigravity} {
		t.Run(platform, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			groupID, accountID := int64(9200), int64(9201)
			group := &service.Group{ID: groupID, Hydrated: true, Platform: platform, Status: service.StatusActive, RateMultiplier: 1}
			account := &service.Account{ID: accountID, Platform: platform, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Concurrency: 1, Priority: 1,
				AccountGroups: []service.AccountGroup{{AccountID: accountID, GroupID: groupID}},
				Credentials:   map[string]any{"api_key": "synthetic-test", "model_mapping": map[string]any{"gemini-2.5-flash": "gemini-2.5-flash"}}}
			if platform == service.PlatformAntigravity {
				account.Type = service.AccountTypeOAuth
				account.Credentials["access_token"] = "synthetic-test"
				account.Credentials["project_id"] = "synthetic-test-project"
				account.Credentials["expires_at"] = time.Now().Add(time.Hour).Format(time.RFC3339)
			}
			schedulerCache := &bucketRecordingSchedulerCache{fakeSchedulerCache: &fakeSchedulerCache{accounts: []*service.Account{account}}}
			h, cleanup := newTestGatewayHandlerWithSchedulerCache(t, group, schedulerCache)
			t.Cleanup(cleanup)
			h.contentModerationService = service.NewContentModerationService(&contentModerationHandlerSettingRepo{values: map[string]string{
				service.SettingKeyRiskControlEnabled: "true", service.SettingKeyContentModerationConfig: `{"enabled":false,"mode":"off","all_groups":true}`,
			}}, &contentModerationHandlerTestRepo{}, nil, nil, nil, nil, nil, nil)
			upstream := &groupProbeGeminiUpstream{t: t}
			if platform == service.PlatformAntigravity {
				// The native Antigravity non-streaming path aggregates SSE
				// through the real settings service (as production wiring does).
				settings := service.NewSettingService(&contentModerationHandlerSettingRepo{}, &config.Config{})
				h.antigravityGatewayService = service.NewAntigravityGatewayService(nil, nil, nil, service.NewAntigravityTokenProvider(nil, nil, nil), nil, upstream, settings, nil)
			}
			h.geminiCompatService = service.NewGeminiMessagesCompatService(nil, nil, nil, nil, nil, nil, upstream, h.antigravityGatewayService, &config.Config{})
			execute := NewGroupProbeExecutor(h, &OpenAIGatewayHandler{}, func(*service.Group, bool) gin.HandlerFunc { return func(c *gin.Context) { c.Next() } })
			latest := make(map[int]service.GroupProbeAttempt)
			result := execute(context.Background(), group, 42, "gemini-2.5-flash", groupProbeGemini, func(row service.GroupProbeAttempt) { latest[row.Sequence] = row })
			require.Equal(t, "success", result.Status, result.Error)
			require.Len(t, upstream.paths, 1)
			require.Len(t, latest, 1)
			require.Equal(t, "success", latest[1].Status)
			require.Equal(t, int64(9201), latest[1].AccountID)
			require.Equal(t, "gemini-2.5-flash", latest[1].UpstreamModel)
			if platform == service.PlatformAntigravity {
				require.Contains(t, upstream.paths[0], ":streamGenerateContent")
			} else {
				require.Contains(t, upstream.paths[0], "/gemini-2.5-flash:generateContent")
			}
		})
	}
}
