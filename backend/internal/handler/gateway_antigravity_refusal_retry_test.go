//go:build unit

package handler

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const (
	refusalText    = `data: {"response":{"candidates":[{"content":{"parts":[{"text":"partial"}]}}]}}` + "\n\n"
	refusalOnly    = `data: {"response":{"candidates":[{"finishReason":"SAFETY"}],"usageMetadata":{"promptTokenCount":100,"cachedContentTokenCount":20,"candidatesTokenCount":5}}}` + "\n\n"
	refusalSuccess = `data: {"response":{"candidates":[{"content":{"parts":[{"text":"accepted"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":12,"candidatesTokenCount":3}}}` + "\n\n"
	refusalDone    = "data: [DONE]\n\n"
)

type refusalRetryUpstream struct {
	service.HTTPUpstream
	attempts   []int64
	rejections int
	prefix     string
	readErr    error
}

func (u *refusalRetryUpstream) Do(_ *http.Request, _ string, id int64, _ int) (*http.Response, error) {
	u.attempts = append(u.attempts, id)
	var body io.Reader = strings.NewReader(refusalSuccess + refusalDone)
	if len(u.attempts) <= u.rejections {
		body = strings.NewReader(u.prefix + refusalOnly)
		if u.readErr != nil {
			body = io.MultiReader(body, iotest.ErrReader(u.readErr))
		} else {
			body = io.MultiReader(body, strings.NewReader(refusalDone))
		}
	}
	return &http.Response{
		StatusCode: http.StatusOK, Body: io.NopCloser(body),
		Header: http.Header{"Content-Type": {"text/event-stream"}},
	}, nil
}

func (u *refusalRetryUpstream) DoWithTLS(req *http.Request, proxy string, id int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxy, id, concurrency)
}

type refusalRetrySlots struct {
	*fakeConcurrencyCache
	cancel   context.CancelFunc
	wait     bool
	calls    int
	granted  []string
	released chan string
}

func (s *refusalRetrySlots) AcquireAccountSlot(_ context.Context, _ int64, _ int, id string) (bool, error) {
	s.calls++
	// Deny selection and the helper's immediate try so the next grant comes
	// from the wait loop. Cancel the parent as that grant is returned.
	if s.wait && (s.calls == 2 || s.calls == 3) {
		return false, nil
	}
	s.granted = append(s.granted, id)
	if len(s.granted) == 2 {
		s.cancel()
	}
	return true, nil
}

func (s *refusalRetrySlots) ReleaseAccountSlot(_ context.Context, _ int64, id string) error {
	s.released <- id
	return nil
}

func runAntigravityRefusal(t *testing.T, endpoint string, up *refusalRetryUpstream, slots *refusalRetrySlots) (*gin.Context, string, chan *service.UsageLog) {
	t.Helper()
	cfg := &config.Config{}
	var schedulerSlots *service.ConcurrencyService
	handlerSlots := service.NewConcurrencyService(&fakeConcurrencyCache{})
	if slots != nil {
		cfg.Gateway.Scheduling.FallbackWaitTimeout = 3 * time.Second
		cfg.Gateway.Scheduling.FallbackMaxWaiting = 1
		schedulerSlots = service.NewConcurrencyService(slots)
		handlerSlots = schedulerSlots
	}
	gid := int64(9300)
	group := &service.Group{ID: gid, Hydrated: true, Platform: service.PlatformAnthropic, Status: service.StatusActive, RateMultiplier: 1}
	const model = "claude-sonnet-4-5"
	accounts := make([]service.Account, 2)
	cache := &fakeSchedulerCache{}
	for i := range accounts {
		id := int64(9301 + i)
		accounts[i] = service.Account{
			ID: id, Priority: i + 1, Platform: service.PlatformAntigravity, Type: service.AccountTypeOAuth,
			Status: service.StatusActive, Schedulable: true, Concurrency: 1,
			Extra: map[string]any{"mixed_scheduling": true},
			Credentials: map[string]any{
				"model_mapping": map[string]any{model: model}, "project_id": "synthetic-project",
				"access_token": "synthetic-token", "expires_at": time.Now().Add(time.Hour).Format(time.RFC3339),
			},
			AccountGroups: []service.AccountGroup{{AccountID: id, GroupID: gid}},
		}
		cache.accounts = append(cache.accounts, &accounts[i])
	}
	created := make(chan *service.UsageLog, 8)
	repo := &grokCredentialHandlerRepo{accounts: accounts}
	snapshot := service.NewSchedulerSnapshotService(cache, nil, nil, nil, nil)
	settings := service.NewSettingService(&contentModerationHandlerSettingRepo{}, cfg)
	gw := service.NewGatewayService(
		repo, &fakeGroupRepo{group: group}, &openAIWSUsageHandlerUsageLogRepoStub{created: created}, &compatStreamUsageBillingRepo{},
		nil, nil, nil, nil, cfg, snapshot, schedulerSlots, service.NewBillingService(cfg, nil), nil, nil, nil, up,
		&service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
	)
	billing := service.NewBillingCacheService(newHandlerInflightCache(100), nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billing.Stop)
	h := &GatewayHandler{
		gatewayService: gw, billingCacheService: billing, cfg: cfg, maxAccountSwitches: 1,
		concurrencyHelper:         NewConcurrencyHelper(handlerSlots, SSEPingFormatClaude, 0),
		antigravityGatewayService: service.NewAntigravityGatewayService(nil, nil, nil, service.NewAntigravityTokenProvider(nil, nil, nil), nil, up, settings, nil),
	}

	body := `{"model":"claude-sonnet-4-5","stream":true,"input":"hello"}`
	if endpoint == "chat/completions" {
		body = `{"model":"claude-sonnet-4-5","stream":true,"messages":[{"role":"user","content":"hello"}]}`
	}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/"+endpoint, strings.NewReader(body))
	c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), ctxkey.RequestID, "synthetic-refusal"))
	if slots != nil {
		ctx, cancel := context.WithCancel(c.Request.Context())
		t.Cleanup(cancel)
		slots.cancel = cancel
		c.Request = c.Request.WithContext(ctx)
	}
	c.Request.Header.Set("Content-Type", "application/json")
	key := &service.APIKey{ID: 9304, UserID: 9305, GroupID: &gid, Group: group, User: &service.User{ID: 9305, Balance: 100, Concurrency: 1}}
	c.Set(string(middleware.ContextKeyAPIKey), key)
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 9305, Concurrency: 1})
	if endpoint == "chat/completions" {
		h.ChatCompletions(c)
	} else {
		h.Responses(c)
	}
	return c, rec.Body.String(), created
}

func nextRefusalUsage(t *testing.T, created <-chan *service.UsageLog) *service.UsageLog {
	t.Helper()
	select {
	case row := <-created:
		return row
	case <-time.After(3 * time.Second):
		t.Fatal("missing attempt usage")
		return nil
	}
}

func TestGatewayAntigravityRefusalRetryThenSuccess(t *testing.T) {
	for _, endpoint := range []string{"chat/completions", "responses"} {
		for _, change := range []bool{false, true} {
			name := "same account"
			if change {
				name = "next account"
			}
			t.Run(endpoint+"/"+name, func(t *testing.T) {
				up := &refusalRetryUpstream{rejections: 1}
				if change {
					up.rejections += (&service.Account{}).GetPoolModeRetryCount()
				}
				c, wire, created := runAntigravityRefusal(t, endpoint, up, nil)
				require.Len(t, up.attempts, up.rejections+1)
				first, last := up.attempts[0], up.attempts[up.rejections]
				require.Equal(t, change, first != last)
				require.Contains(t, wire, "accepted")
				terminal, _ := compatStreamUsageMarkers(endpoint)
				require.Equal(t, 1, strings.Count(wire, terminal))
				require.NotContains(t, wire, "empty_stream")
				require.True(t, c.GetBool(cyberPolicyRecordedKey))
				require.True(t, c.GetBool(opsDedicatedErrorRecordedKey))
				require.Nil(t, service.GetOpsCyberPolicy(c))

				// The audit goroutine and the inline success can arrive in either order.
				failed, success := nextRefusalUsage(t, created), nextRefusalUsage(t, created)
				if failed.OutputTokens == 3 {
					failed, success = success, failed
				}
				require.Equal(t, first, failed.AccountID)
				require.Equal(t, 5, failed.OutputTokens)
				require.Equal(t, service.RequestTypeCyberBlocked, failed.RequestType)
				require.Equal(t, last, success.AccountID)
				require.Equal(t, 3, success.OutputTokens)
				require.NotEqual(t, service.RequestTypeCyberBlocked, success.RequestType)
				require.Equal(t, failed.RequestID, success.RequestID)
				require.Empty(t, created)
			})
		}
	}
}

func TestGatewayAntigravityRefusalTerminalAttempts(t *testing.T) {
	for _, endpoint := range []string{"chat/completions", "responses"} {
		for _, tc := range []struct {
			name string
			err  error
		}{
			{"cancel after text", context.Canceled},
			{"read failure after text", io.ErrUnexpectedEOF},
			{"all refused", nil},
		} {
			t.Run(endpoint+"/"+tc.name, func(t *testing.T) {
				up := &refusalRetryUpstream{rejections: 2 * (1 + (&service.Account{}).GetPoolModeRetryCount()), prefix: refusalText, readErr: tc.err}
				if tc.err == nil {
					up.prefix = ""
				}
				c, wire, created := runAntigravityRefusal(t, endpoint, up, nil)
				require.NotEmpty(t, up.attempts)
				require.True(t, c.GetBool(cyberPolicyRecordedKey))
				mark := service.GetOpsCyberPolicy(c)
				require.NotNil(t, mark)
				require.Equal(t, "refusal", mark.Code)
				require.Equal(t, 100, mark.UpstreamInTok)
				require.Equal(t, 5, mark.UpstreamOutTok)
				require.NotContains(t, wire, "accepted")
				require.NotContains(t, wire, "response.completed")
				require.NotContains(t, wire, "[DONE]")
				if tc.err != nil {
					require.Len(t, up.attempts, 1)
					require.Contains(t, wire, "partial")
					if tc.err == io.ErrUnexpectedEOF {
						require.Contains(t, wire, "stream_read_error")
					}
				} else {
					require.NotEqual(t, up.attempts[0], up.attempts[len(up.attempts)-1])
					require.NotContains(t, wire, "partial")
				}
				// The error path submits evidence through the existing cyber log,
				// not a successful ForwardResult. This stub only observes submissions.
				row := nextRefusalUsage(t, created)
				require.Equal(t, up.attempts[0], row.AccountID)
				require.Equal(t, 5, row.OutputTokens)
				require.Equal(t, service.RequestTypeCyberBlocked, row.RequestType)
				require.Empty(t, created)
			})
		}
	}
}

func TestGatewayAntigravityRefusalCancelAtRetrySlot(t *testing.T) {
	for _, endpoint := range []string{"chat/completions", "responses"} {
		for _, acquisition := range []string{"immediate", "wait"} {
			t.Run(endpoint+"/"+acquisition, func(t *testing.T) {
				slots := &refusalRetrySlots{
					fakeConcurrencyCache: &fakeConcurrencyCache{},
					wait:                 acquisition == "wait",
					released:             make(chan string, 4),
				}
				up := &refusalRetryUpstream{rejections: 1}
				c, wire, created := runAntigravityRefusal(t, endpoint, up, slots)

				require.ErrorIs(t, c.Request.Context().Err(), context.Canceled)
				require.Len(t, slots.granted, 2)
				require.Len(t, up.attempts, 1)
				require.Equal(t, statusClientClosedRequest, c.Writer.Status())
				require.Empty(t, wire)
				require.False(t, c.Writer.Written())
				require.True(t, c.GetBool(cyberPolicyRecordedKey))
				mark := service.GetOpsCyberPolicy(c)
				require.NotNil(t, mark)
				require.Equal(t, "refusal", mark.Code)
				require.Equal(t, 100, mark.UpstreamInTok)
				require.Equal(t, 5, mark.UpstreamOutTok)

				row := nextRefusalUsage(t, created)
				require.Equal(t, up.attempts[0], row.AccountID)
				require.Equal(t, service.RequestTypeCyberBlocked, row.RequestType)
				require.Equal(t, 5, row.OutputTokens)
				require.Empty(t, created)

				// The context hook and explicit cleanup share wrapReleaseOnDone.
				var returned []string
				for len(returned) < len(slots.granted) {
					select {
					case id := <-slots.released:
						returned = append(returned, id)
					case <-time.After(time.Second):
						t.Fatal("account slot was not released")
					}
				}
				require.ElementsMatch(t, slots.granted, returned)
				require.Empty(t, slots.released)
			})
		}
	}
}
