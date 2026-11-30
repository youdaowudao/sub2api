//go:build unit && !red_old

package handler

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/securityaudit"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const speechHandlerBody = `{"model":"public-speech","input":"speech prompt","voice":"test voice","instructions":"not audited","speed":1.2}`
const speechHandlerAudio = "ID3\x04\x00\x00\x00\x00\x00\x00audio-fixture"

type speechHealthRecorder struct {
	calls, forbiddenCalls, resets int
}

func (r *speechHealthRecorder) RecordOpenAIAPIKeyHealthFailure(context.Context, int64, int, int) (int64, bool, error) {
	r.calls++
	return 1, true, nil
}
func (r *speechHealthRecorder) IncrementOpenAI403Count(context.Context, int64, int) (int64, error) {
	r.forbiddenCalls++
	return 1, nil
}
func (r *speechHealthRecorder) ResetOpenAI403Count(context.Context, int64) error {
	r.resets++
	return nil
}

type speechHandlerSettingRepo struct {
	service.SettingRepository
	advanced bool
}

func (r *speechHandlerSettingRepo) GetMultiple(context.Context, []string) (map[string]string, error) {
	return map[string]string{"openai_advanced_scheduler_enabled": fmt.Sprint(r.advanced)}, nil
}
func (r *speechHandlerSettingRepo) GetValue(_ context.Context, key string) (string, error) {
	if key == service.SettingKeyOpenAIAPIKeyHealthBreakerSettings {
		return `{"enabled":true,"window_minutes":1,"failure_threshold":1,"cooldown_minutes":5}`, nil
	}
	return "", service.ErrSettingNotFound
}
func (*speechHandlerSettingRepo) SetMultiple(context.Context, map[string]string) error { return nil }

func speechHTTPResponse(status int, mime, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": {mime}, "X-Request-Id": {"same-upstream-request-id"}, "Retry-After": {"3"}},
		Body:       io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body)),
	}
}

type speechHandlerFixture struct {
	h        *OpenAIGatewayHandler
	repo     *grokCredentialHandlerRepo
	health   *speechHealthRecorder
	slots    *grokMediaSlotsCache
	upstream *grokMediaSlotUpstream
	billing  *compatStreamUsageBillingRepo
	usage    *openAIWSUsageHandlerUsageLogRepoStub
}

func newSpeechHandlerFixture(t *testing.T, advanced bool, count int) *speechHandlerFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{RunMode: config.RunModeStandard}
	cfg.Default.RateMultiplier = 1
	cfg.Gateway.MaxAccountSwitches = 1
	cfg.Gateway.OpenAIWS.LBTopK = 1
	settingsRepo := &speechHandlerSettingRepo{advanced: advanced}
	settings := service.NewSettingService(settingsRepo, nil)
	require.NoError(t, settings.UpdateSettings(context.Background(), &service.SystemSettings{OpenAIAdvancedSchedulerEnabled: advanced}))
	t.Cleanup(func() { require.NoError(t, settings.UpdateSettings(context.Background(), &service.SystemSettings{})) })
	accounts := routeCapabilityTestAccounts(count)
	for i := range accounts {
		accounts[i].Concurrency = 2
		accounts[i].Extra = map[string]any{service.AccountExtraUpstreamRequestIDHeader: "X-Request-Id"}
		accounts[i].Credentials["openai_capabilities"] = []any{"media_multi_endpoint", "videos", "chat_completions", "audio_speech", "embeddings"}
		accounts[i].Credentials["openai_videos"] = map[string]any{
			"resolutions": []any{"720p"}, "min_seconds": 5, "max_seconds": 5, "default_seconds": 5,
		}
		accounts[i].Credentials["model_mapping"] = map[string]any{
			"channel-speech": "upstream-gemini-tts", "gpt-5.4": "gpt-5.4", "video-model": "video-model",
		}
		require.True(t, accounts[i].SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityAudioSpeech))
		require.True(t, accounts[i].SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityVideos))
	}
	repo := &grokCredentialHandlerRepo{accounts: accounts}
	health := &speechHealthRecorder{}
	limiter := service.NewRateLimitService(repo, nil, cfg, nil, nil)
	limiter.SetSettingService(settings)
	limiter.SetOpenAIAPIKeyHealthCache(health)
	limiter.SetOpenAI403CounterCache(health)
	usage := &openAIWSUsageHandlerUsageLogRepoStub{created: make(chan *service.UsageLog, 10)}
	billing := &compatStreamUsageBillingRepo{}
	billingCache := service.NewBillingCacheService(&preOutputRecoveryBillingCache{newHandlerInflightCache(100)}, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingCache.Stop)
	slots := &grokMediaSlotsCache{accounts: map[string]int64{}, users: map[string]int64{}}
	concurrency := service.NewConcurrencyService(slots)
	upstream := &grokMediaSlotUpstream{}
	ch := service.NewChannelService(&openAIWSUsageHandlerChannelRepoStub{
		channels: []service.Channel{{ID: 33, Status: service.StatusActive, GroupIDs: []int64{3131},
			BillingModelSource: service.BillingModelSourceUpstream,
			ModelMapping:       map[string]map[string]string{service.PlatformOpenAI: {"public-speech": "channel-speech"}},
		}}, groupPlatforms: map[int64]string{3131: service.PlatformOpenAI},
	}, nil, nil, nil, nil)
	billingService := service.NewBillingService(cfg, nil)
	gateway := service.NewOpenAIGatewayService(repo, usage, billing, nil, nil, nil, nil, cfg, nil, concurrency, billingService, limiter, billingCache, upstream, &service.DeferredService{}, nil, nil, service.NewModelPricingResolver(ch, billingService), ch, nil, settings, nil)
	h := NewOpenAIGatewayHandler(gateway, concurrency, billingCache, service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg), nil, nil, nil, nil, cfg)
	return &speechHandlerFixture{h: h, repo: repo, health: health, slots: slots, upstream: upstream, billing: billing, usage: usage}
}

func speechHandlerContext(t *testing.T, path, body string) (*gin.Context, *httptest.ResponseRecorder, *service.APIKey) {
	t.Helper()
	c, rec := newOpenAIResponsesFailoverTestContext(t, nil)
	key, ok := middleware.GetAPIKeyFromContext(c)
	require.True(t, ok)
	key.UserID = key.User.ID
	key.User.Status = service.StatusActive
	key.User.Balance = 100
	key.Group.Status = service.StatusActive
	key.Group.Hydrated = true
	key.Group.RateMultiplier = 2
	price, token := 0.125, 0.000001
	key.Group.ModelPricing = []service.ChannelModelPricing{
		{Models: []string{"public-speech"}, BillingMode: service.BillingModePerRequest, PerRequestPrice: &price},
		{Models: []string{"gpt-5.4"}, BillingMode: service.BillingModeToken, InputPrice: &token, OutputPrice: &token},
	}
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: key.UserID, Concurrency: 2})
	c.Request = httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	ctx := context.WithValue(c.Request.Context(), ctxkey.Group, key.Group)
	ctx = context.WithValue(ctx, ctxkey.UserID, key.UserID)
	c.Request = c.Request.WithContext(ctx)
	return c, rec, key
}

func TestOpenAISpeechHandlerMappedSuccessFailoverAndAudit(t *testing.T) {
	for _, advanced := range []bool{false, true} {
		t.Run(fmt.Sprint("advanced=", advanced), func(t *testing.T) {
			f := newSpeechHandlerFixture(t, advanced, 2)
			var accountIDs []int64
			f.upstream.call = func(req *http.Request, id int64) (*http.Response, error) {
				accountIDs = append(accountIDs, id)
				require.Equal(t, "/v1/audio/speech", req.URL.Path)
				require.Equal(t, http.MethodPost, req.Method)
				require.Equal(t, "Bearer test-key", req.Header.Get("Authorization"))
				_, ok := req.Context().Deadline()
				require.True(t, ok)
				payload, err := io.ReadAll(req.Body)
				require.NoError(t, err)
				require.Equal(t, "upstream-gemini-tts", gjson.GetBytes(payload, "model").String())
				require.Equal(t, "speech prompt", gjson.GetBytes(payload, "input").String())
				require.Equal(t, "test voice", gjson.GetBytes(payload, "voice").String())
				require.Equal(t, "not audited", gjson.GetBytes(payload, "instructions").String())
				if len(accountIDs) == 1 {
					return speechHTTPResponse(429, "application/json", `{"error":{"message":"private rejection text"}}`), nil
				}
				return speechHTTPResponse(200, "audio/mpeg", speechHandlerAudio), nil
			}
			engine := &handlerPromptEngine{mode: securityaudit.ModeBlocking, decision: &securityaudit.PromptDecision{Kind: securityaudit.DecisionAllow, AllowNextStage: true}}
			f.h.securityAuditCoordinator = securityaudit.NewCoordinator(nil, engine)
			c, rec, _ := speechHandlerContext(t, "/audio/speech", speechHandlerBody)
			f.h.Speech(c)
			require.Equal(t, 200, rec.Code, rec.Body.String())
			require.Equal(t, speechHandlerAudio, rec.Body.String())
			require.Equal(t, "audio/mpeg", rec.Header().Get("Content-Type"))
			require.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))
			require.Equal(t, fmt.Sprint(len(speechHandlerAudio)), rec.Header().Get("Content-Length"))
			require.Len(t, accountIDs, 2)
			require.NotEqual(t, accountIDs[0], accountIDs[1])
			require.Len(t, f.billing.commands, 1)
			cmd := f.billing.commands[0]
			require.Equal(t, accountIDs[1], cmd.AccountID)
			require.Equal(t, 0.25, cmd.BalanceCost)
			require.Equal(t, service.HashUsageRequestPayload([]byte(speechHandlerBody)), cmd.RequestPayloadHash)
			require.True(t, strings.HasPrefix(cmd.RequestID, "openai_speech:"))
			require.Len(t, f.usage.created, 1)
			log := <-f.usage.created
			require.Equal(t, "public-speech", log.RequestedModel)
			require.Equal(t, "upstream-gemini-tts", *log.UpstreamModel)
			require.Equal(t, "public-speech→channel-speech→upstream-gemini-tts", *log.ModelMappingChain)
			require.Equal(t, EndpointAudioSpeech, *log.InboundEndpoint)
			require.Equal(t, EndpointAudioSpeech, *log.UpstreamEndpoint)
			require.Equal(t, "same-upstream-request-id", *log.UpstreamRequestID)
			evaluated, enqueued, requests := engine.snapshot()
			require.Equal(t, 1, evaluated)
			require.Zero(t, enqueued)
			require.Len(t, requests, 1)
			require.Equal(t, "public-speech", requests[0].Model)
			require.Equal(t, EndpointAudioSpeech, requests[0].Endpoint)
			require.JSONEq(t, `{"messages":[{"role":"user","content":"speech prompt"}]}`, string(requests[0].Body))
			f.slots.assertReleased(t)
			require.Zero(t, f.health.calls)
			require.Zero(t, f.health.forbiddenCalls)
			require.Zero(t, f.health.resets)
			require.Zero(t, f.h.gatewayService.SnapshotOpenAIAccountSchedulerMetrics().RuntimeStatsAccountCount)
		})
	}
}

func TestOpenAISpeechFailuresDoNotPoisonMixedAccount(t *testing.T) {
	for _, advanced := range []bool{false, true} {
		for _, status := range []int{401, 402, 403, 429, 500} {
			t.Run(fmt.Sprintf("advanced=%v/status=%d", advanced, status), func(t *testing.T) {
				f := newSpeechHandlerFixture(t, advanced, 1)
				var upstreamIDs []int64
				f.upstream.call = func(req *http.Request, id int64) (*http.Response, error) {
					upstreamIDs = append(upstreamIDs, id)
					switch req.URL.Path {
					case "/v1/audio/speech":
						return speechHTTPResponse(status, "application/json", `{"error":{"message":"private spoken input and failure body"}}`), nil
					case "/v1/responses":
						return speechHTTPResponse(200, "application/json", `{"id":"resp_ok","object":"response","model":"gpt-5.4","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"normal chat"}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`), nil
					default:
						t.Fatalf("unexpected upstream endpoint %s", req.URL.Path)
						return nil, nil
					}
				}
				c, rec, key := speechHandlerContext(t, "/v1/audio/speech", speechHandlerBody)
				f.h.Speech(c)
				require.GreaterOrEqual(t, rec.Code, 400, rec.Body.String())
				require.NotContains(t, rec.Body.String(), "private spoken input")
				require.Equal(t, []int64{1}, upstreamIDs, "never retry the same account")
				require.Empty(t, f.billing.commands)
				require.Empty(t, f.usage.created)
				require.Zero(t, f.health.calls)
				require.Zero(t, f.health.forbiddenCalls)
				require.Zero(t, f.health.resets)
				require.Empty(t, f.repo.setErrorIDs)
				require.Empty(t, f.repo.setTempIDs)
				require.Empty(t, f.repo.rateLimitIDs)
				require.Empty(t, f.repo.updateExtraIDs)
				require.Zero(t, f.h.gatewayService.SnapshotOpenAIAccountSchedulerMetrics().RuntimeStatsAccountCount)
				f.slots.assertReleased(t)
				account, err := f.repo.GetByID(context.Background(), 1)
				require.NoError(t, err)
				require.True(t, account.IsSchedulable())
				// The same account is still selected by the original video capability.
				video, _, err := f.h.gatewayService.SelectAccountWithSchedulerForCapability(context.Background(), key.GroupID, "", "", "video-model", nil, service.OpenAIUpstreamTransportHTTPSSE, service.OpenAIEndpointCapabilityVideos, false, false, false)
				require.NoError(t, err)
				require.NotNil(t, video)
				require.EqualValues(t, 1, video.Account.ID)
				if video.ReleaseFunc != nil {
					video.ReleaseFunc()
				}
				// Exercise actual conversation forwarding, not just the capability bit.
				chat, chatRec, _ := speechHandlerContext(t, "/v1/responses", `{"model":"gpt-5.4","input":"hello","stream":false}`)
				f.h.Responses(chat)
				require.Equal(t, 200, chatRec.Code, chatRec.Body.String())
				require.Contains(t, chatRec.Body.String(), "normal chat")
				require.Equal(t, []int64{1, 1}, upstreamIDs)
				f.slots.assertReleased(t)
			})
		}
	}
}

func TestOpenAISpeechHandlerNoReplayAmbiguousOrInvalidResponse(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     int
		mime, body string
		err        error
	}{
		{"5xx", 500, "application/json", `{"error":{"message":"server failed"}}`, nil},
		{"ambiguous429", 429, "application/json", `{"error":{"message":"denied"},"audio":"generated"}`, nil},
		{"wrong200", 200, "application/json", `{"audio":"data"}`, nil},
		{"transport", 0, "", "", io.ErrUnexpectedEOF},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSpeechHandlerFixture(t, false, 2)
			f.upstream.call = func(*http.Request, int64) (*http.Response, error) {
				if tc.err != nil {
					return nil, tc.err
				}
				return speechHTTPResponse(tc.status, tc.mime, tc.body), nil
			}
			c, rec, _ := speechHandlerContext(t, "/v1/audio/speech", speechHandlerBody)
			f.h.Speech(c)
			require.GreaterOrEqual(t, rec.Code, 400, rec.Body.String())
			require.Equal(t, 1, f.upstream.calls)
			require.Empty(t, f.billing.commands)
			require.Empty(t, f.usage.created)
			f.slots.assertReleased(t)
		})
	}
}

func TestOpenAISpeechHandlerLocalGatesAndAudit(t *testing.T) {
	for _, name := range []string{"block", "async", "no_price", "zero_price", "no_capability", "simple", "expired_deadline", "buffer_limit"} {
		t.Run(name, func(t *testing.T) {
			f := newSpeechHandlerFixture(t, false, 1)
			f.upstream.call = func(*http.Request, int64) (*http.Response, error) {
				return speechHTTPResponse(200, "audio/mpeg", speechHandlerAudio), nil
			}
			c, rec, key := speechHandlerContext(t, "/v1/audio/speech", speechHandlerBody)
			engine := blockingHandlerPromptEngine()
			want := 400
			switch name {
			case "block":
				f.h.securityAuditCoordinator = securityaudit.NewCoordinator(nil, engine)
				want = 403
			case "async":
				engine = &handlerPromptEngine{mode: securityaudit.ModeAsync}
				f.h.securityAuditCoordinator = securityaudit.NewCoordinator(nil, engine)
				want = 200
			case "no_price":
				key.Group.ModelPricing = nil
			case "zero_price":
				price := float64(0)
				key.Group.ModelPricing[0].PerRequestPrice = &price
			case "no_capability":
				f.repo.accounts[0].Credentials["openai_capabilities"] = []any{"media_multi_endpoint", "videos", "chat_completions"}
				want = 503
			case "simple":
				f.h.cfg.RunMode = config.RunModeSimple
				want = 404
			case "expired_deadline":
				c.Set(openAISpeechStartKey, time.Now().Add(-121*time.Second))
				want = 504
			case "buffer_limit":
				ctx, release := pkghttputil.WithRequestBodyMemoryBudget(c.Request.Context(), pkghttputil.NewBodyMemoryBudget(4))
				defer release()
				c.Request = c.Request.WithContext(ctx)
				want = 503
			}
			f.h.Speech(c)
			require.Equal(t, want, rec.Code, rec.Body.String())
			if name == "async" {
				evaluated, enqueued, requests := engine.snapshot()
				require.Zero(t, evaluated)
				require.Equal(t, 1, enqueued)
				require.JSONEq(t, `{"messages":[{"role":"user","content":"speech prompt"}]}`, string(requests[0].Body))
				require.Len(t, f.billing.commands, 1)
				require.Equal(t, 1, f.upstream.calls)
			} else {
				require.Zero(t, f.upstream.calls)
				require.Empty(t, f.billing.commands)
				require.Empty(t, f.usage.created)
			}
			if name == "block" {
				evaluated, _, requests := engine.snapshot()
				require.Equal(t, 1, evaluated)
				require.JSONEq(t, `{"messages":[{"role":"user","content":"speech prompt"}]}`, string(requests[0].Body))
				require.Zero(t, f.slots.userAcquired)
			}
			f.slots.assertReleased(t)
		})
	}
}

func TestOpenAISpeechCurrentExecutionUsesActualAccountAndModel(t *testing.T) {
	f := newSpeechHandlerFixture(t, false, 1)
	tracker := f.h.gatewayService.RunningTracker()
	c, rec, key := speechHandlerContext(t, "/v1/audio/speech", speechHandlerBody)
	c.Request = c.Request.WithContext(service.WithRunningTracker(c.Request.Context(), tracker))
	f.upstream.call = func(req *http.Request, id int64) (*http.Response, error) {
		rows := tracker.Snapshot().Rows
		require.Len(t, rows, 1)
		row := rows[0]
		require.Equal(t, id, row.AccountID)
		require.Equal(t, key.UserID, row.UserID)
		require.Equal(t, key.ID, row.APIKeyID)
		require.Equal(t, *key.GroupID, *row.GroupID)
		require.Equal(t, "public-speech", row.RequestedModel)
		require.Equal(t, "upstream-gemini-tts", row.UpstreamModel)
		require.Equal(t, service.PlatformOpenAI, row.Platform)
		return speechHTTPResponse(http.StatusOK, "audio/mpeg", speechHandlerAudio), nil
	}
	f.h.Speech(c)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, 1, f.upstream.calls)
	require.Empty(t, tracker.Snapshot().Rows)
}
