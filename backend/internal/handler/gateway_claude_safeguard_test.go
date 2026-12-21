package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/testutil"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type captureModerationRepo struct {
	mu           sync.Mutex
	logs         []service.ContentModerationLog
	countCalls   int
	emailUpdates int
}

func (r *captureModerationRepo) CreateLog(_ context.Context, log *service.ContentModerationLog) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if log != nil {
		log.ID = int64(len(r.logs) + 1)
		r.logs = append(r.logs, *log)
	}
	return nil
}

func (r *captureModerationRepo) UpdateLogEmailSent(context.Context, int64, bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.emailUpdates++
	return nil
}

func (r *captureModerationRepo) SearchModerationAccounts(context.Context, service.ContentModerationAccountSearchFilter) ([]service.ContentModerationExcludedAccount, error) {
	return nil, nil
}

func (r *captureModerationRepo) ListModerationAccountsByIDs(context.Context, []int64) ([]service.ContentModerationExcludedAccount, error) {
	return nil, nil
}

func (r *captureModerationRepo) ListLogs(context.Context, service.ContentModerationLogFilter) ([]service.ContentModerationLog, *pagination.PaginationResult, error) {
	return nil, nil, nil
}

func (r *captureModerationRepo) CountFlaggedByUserSince(context.Context, int64, time.Time, bool) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.countCalls++
	return 0, nil
}

func (r *captureModerationRepo) CleanupExpiredLogs(context.Context, time.Time, time.Time) (*service.ContentModerationCleanupResult, error) {
	return &service.ContentModerationCleanupResult{}, nil
}

func (r *captureModerationRepo) snapshot() []service.ContentModerationLog {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]service.ContentModerationLog, len(r.logs))
	copy(out, r.logs)
	return out
}

type staticHandlerSettingRepo struct {
	values map[string]string
}

func (r *staticHandlerSettingRepo) Get(ctx context.Context, key string) (*service.Setting, error) {
	v, err := r.GetValue(ctx, key)
	if err != nil {
		return nil, err
	}
	return &service.Setting{Key: key, Value: v}, nil
}

func (r *staticHandlerSettingRepo) GetValue(_ context.Context, key string) (string, error) {
	if v, ok := r.values[key]; ok {
		return v, nil
	}
	return "", service.ErrSettingNotFound
}

func (r *staticHandlerSettingRepo) Set(context.Context, string, string) error { return nil }
func (r *staticHandlerSettingRepo) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	out := make(map[string]string, len(keys))
	for _, k := range keys {
		out[k] = r.values[k]
	}
	return out, nil
}
func (r *staticHandlerSettingRepo) SetMultiple(context.Context, map[string]string) error { return nil }
func (r *staticHandlerSettingRepo) GetAll(context.Context) (map[string]string, error) {
	return r.values, nil
}
func (r *staticHandlerSettingRepo) Delete(context.Context, string) error { return nil }

func TestOpenAIGatewayHandler_RecordCyberPolicyCapturePrompt(t *testing.T) {
	gin.SetMode(gin.TestMode)
	modRepo := &captureModerationRepo{}
	cmSvc := service.NewContentModerationService(
		&staticHandlerSettingRepo{values: map[string]string{service.SettingKeyRiskControlEnabled: "true"}},
		modRepo, nil, nil, nil, nil, nil, nil,
	)
	t.Cleanup(cmSvc.Stop)

	h := &OpenAIGatewayHandler{contentModerationService: cmSvc}
	apiKey := &service.APIKey{
		ID:   9,
		Name: "dev-key",
		User: &service.User{ID: 77, Email: "dev@example.com"},
	}
	account := &service.Account{ID: 3, Platform: service.PlatformOpenAI}

	t.Run("cyber_policy_records_user_prompt_with_preserved_url", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		body := []byte(`{"model":"gpt-6.3-astra","messages":[{"role":"user","content":"测试 https://target.example.com/admin?token=tok_secret_123 的越权漏洞"}]}`)

		service.MarkOpsCyberPolicy(c, service.CyberPolicyMark{
			Code:           "cyber_policy",
			Message:        "This content was flagged for possible cybersecurity risk. Apply via https://openai.com/form/cyber",
			Body:           `{"type":"response.failed","response":{"error":{"code":"cyber_policy"}}}`,
			UpstreamStatus: http.StatusOK,
		})
		h.recordCyberPolicyIfMarked(c, apiKey, account, nil, "gpt-6.3-astra", false, body, service.ChannelUsageFields{}, "")

		require.Eventually(t, func() bool {
			return len(modRepo.snapshot()) == 1
		}, 2*time.Second, 10*time.Millisecond)

		log := modRepo.snapshot()[0]
		require.Equal(t, service.ContentModerationActionCyberPolicy, log.Action)
		require.Contains(t, log.InputExcerpt, "https://target.example.com/admin?token=[已脱敏]")
		require.NotContains(t, log.InputExcerpt, "tok_secret_123")
		require.Contains(t, log.Error, "https://openai.com/form/cyber")
	})
}

type safeguardEmptyAccountRepo struct{ gatewayModelsAccountRepoStub }

func (r *safeguardEmptyAccountRepo) ListSchedulableByGroupIDAndPlatforms(ctx context.Context, id int64, _ []string) ([]service.Account, error) {
	return r.ListSchedulableByGroupID(ctx, id)
}
func (r *safeguardEmptyAccountRepo) ListSchedulableByGroupIDAndPlatform(ctx context.Context, id int64, _ string) ([]service.Account, error) {
	return r.ListSchedulableByGroupID(ctx, id)
}

func TestGatewayHandler_ResponsesRejectsCyberSessionBlockedForNonPoolGroup(t *testing.T) {
	for _, header := range []struct{ name, value string }{
		{"existing_session_header", "Session-Id"},
		{"claude_code_session_header", "X-Claude-Code-Session-Id"},
	} {
		t.Run(header.name, func(t *testing.T) {
			runGatewaySafeguardBlockedResponsesTest(t, header.value)
		})
	}
}

func runGatewaySafeguardBlockedResponsesTest(t *testing.T, sessionHeader string) {
	gin.SetMode(gin.TestMode)
	gatewayCache := testutil.NewRedisGatewayCache(t)
	settingRepo := &staticHandlerSettingRepo{values: map[string]string{
		service.SettingKeyCyberSessionBlockEnabled:    "true",
		service.SettingKeyCyberSessionBlockTTLSeconds: "60",
	}}
	settingSvc := service.NewSettingService(settingRepo, nil)
	cfg := &config.Config{}
	cfg.RunMode = config.RunModeSimple
	cfg.Default.RateMultiplier = 1

	groupID := int64(3101)
	anthropicGroup := &service.Group{
		ID:               groupID,
		Hydrated:         true,
		Name:             "anthropic-non-pool",
		Platform:         service.PlatformAnthropic,
		Status:           service.StatusActive,
		SubscriptionType: service.SubscriptionTypeStandard,
		RateMultiplier:   1,
	}
	bs := service.NewBillingService(cfg, nil)
	gwSvc := service.NewGatewayService(
		&safeguardEmptyAccountRepo{}, nil, nil, nil, nil, nil, nil, gatewayCache, cfg, nil, nil, bs, nil, nil, nil,
		nil, nil, nil, nil, nil, nil, settingSvc, nil, nil, nil, nil, nil, nil,
	)
	billingCache := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingCache.Stop)

	h := &GatewayHandler{
		gatewayService:      gwSvc,
		settingService:      settingSvc,
		billingCacheService: billingCache,
		concurrencyHelper: NewConcurrencyHelper(service.NewConcurrencyService(&concurrencyCacheMock{
			acquireUserSlotFn: func(context.Context, int64, int, string) (bool, error) { return true, nil },
		}), SSEPingFormatClaude, 0),
		cfg: cfg,
	}

	body := `{"model":"claude-opus-4-6","input":"continue blocked session"}`
	seedReq := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body))
	seedReq.Header.Set(sessionHeader, "550e8400-e29b-41d4-a716-446655440000")
	seedCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
	seedCtx.Request = seedReq

	apiKey := &service.APIKey{
		ID:      88,
		UserID:  501,
		GroupID: &groupID,
		Group:   anthropicGroup,
		User:    &service.User{ID: 501, Concurrency: 5, Balance: 100, Status: service.StatusActive},
	}
	block := buildCyberSessionBlock(apiKey.ID, seedCtx, []byte(body))
	require.NotEmpty(t, block.Keys)
	store, ok := gatewayCache.(service.CyberSessionBlockStore)
	require.True(t, ok)
	require.NoError(t, store.SetCyberSessionBlocked(context.Background(), block, time.Minute))

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Request.Header.Set(sessionHeader, "550e8400-e29b-41d4-a716-446655440000")
	c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), ctxkey.Group, anthropicGroup))
	c.Set(string(middleware2.ContextKeyAPIKey), apiKey)
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 501, Concurrency: 5})

	h.Responses(c)

	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "session_blocked_by_cyber_policy")
}
