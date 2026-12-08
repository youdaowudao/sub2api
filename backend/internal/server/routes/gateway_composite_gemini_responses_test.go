//go:build unit

package routes

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// All fixture APIs exist on the pre-update main branch. The RED assertion
// exercises the registered route, ownership resolver, selector and real handler.
type nativePoolAccounts struct {
	service.AccountRepository
	accounts []service.Account
}

func (r *nativePoolAccounts) selectAccounts(platforms []string) []service.Account {
	var result []service.Account
	for _, a := range r.accounts {
		if len(platforms) == 0 {
			result = append(result, a)
			continue
		}
		for _, p := range platforms {
			if a.Platform == p {
				result = append(result, a)
				break
			}
		}
	}
	return result
}
func (r *nativePoolAccounts) GetByID(_ context.Context, id int64) (*service.Account, error) {
	for _, a := range r.accounts {
		if a.ID == id {
			return &a, nil
		}
	}
	return nil, nil
}
func (r *nativePoolAccounts) GetByIDs(ctx context.Context, ids []int64) ([]*service.Account, error) {
	var result []*service.Account
	for _, id := range ids {
		a, _ := r.GetByID(ctx, id)
		if a != nil {
			result = append(result, a)
		}
	}
	return result, nil
}
func (r *nativePoolAccounts) ListModelAvailabilityCandidates(context.Context, *int64, []string, bool) ([]service.Account, error) {
	return r.selectAccounts(nil), nil
}
func (r *nativePoolAccounts) ListSchedulable(context.Context) ([]service.Account, error) {
	return r.selectAccounts(nil), nil
}
func (r *nativePoolAccounts) ListSchedulableByGroupID(context.Context, int64) ([]service.Account, error) {
	return r.selectAccounts(nil), nil
}
func (r *nativePoolAccounts) ListSchedulableByPlatform(_ context.Context, p string) ([]service.Account, error) {
	return r.selectAccounts([]string{p}), nil
}
func (r *nativePoolAccounts) ListSchedulableByGroupIDAndPlatform(_ context.Context, _ int64, p string) ([]service.Account, error) {
	return r.selectAccounts([]string{p}), nil
}
func (r *nativePoolAccounts) ListSchedulableByPlatforms(_ context.Context, p []string) ([]service.Account, error) {
	return r.selectAccounts(p), nil
}
func (r *nativePoolAccounts) ListSchedulableByGroupIDAndPlatforms(_ context.Context, _ int64, p []string) ([]service.Account, error) {
	return r.selectAccounts(p), nil
}

type nativePoolGroup struct {
	service.GroupRepository
	group *service.Group
}

func (r *nativePoolGroup) GetByID(context.Context, int64) (*service.Group, error) {
	return r.group, nil
}
func (r *nativePoolGroup) GetByIDLite(context.Context, int64) (*service.Group, error) {
	return r.group, nil
}

type nativePoolAdmission struct {
	service.ConcurrencyCache
	service.BillingCache
	mu                                                         sync.Mutex
	userHeld, accountHeld, accountAcquires, reserves, releases int
	holds                                                      map[string]float64
}

func (a *nativePoolAdmission) AcquireUserSlot(context.Context, int64, int, string) (bool, error) {
	a.userHeld++
	return true, nil
}
func (a *nativePoolAdmission) ReleaseUserSlot(context.Context, int64, string) error {
	a.userHeld--
	return nil
}
func (a *nativePoolAdmission) AcquireAccountSlot(context.Context, int64, int, string) (bool, error) {
	a.accountHeld++
	a.accountAcquires++
	return true, nil
}
func (a *nativePoolAdmission) ReleaseAccountSlot(context.Context, int64, string) error {
	a.accountHeld--
	return nil
}
func (a *nativePoolAdmission) GetAccountConcurrencyBatch(_ context.Context, ids []int64) (map[int64]int, error) {
	result := make(map[int64]int, len(ids))
	for _, id := range ids {
		result[id] = 0
	}
	return result, nil
}
func (a *nativePoolAdmission) GetAccountConcurrency(context.Context, int64) (int, error) {
	return 0, nil
}
func (a *nativePoolAdmission) GetAccountWaitingCount(context.Context, int64) (int, error) {
	return 0, nil
}
func (a *nativePoolAdmission) GetUserConcurrency(context.Context, int64) (int, error) { return 0, nil }
func (a *nativePoolAdmission) GetUserBalance(context.Context, int64) (float64, error) {
	return 100, nil
}
func (a *nativePoolAdmission) GetUserPlatformQuotaCache(context.Context, int64, string) (*service.UserPlatformQuotaCacheEntry, bool, error) {
	return nil, false, nil
}
func (a *nativePoolAdmission) ReserveInflightBalance(_ context.Context, _ int64, id string, amount, _ float64, _ time.Duration) (bool, float64, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.holds[id] = amount
	a.reserves++
	return true, 0, nil
}
func (a *nativePoolAdmission) ReleaseInflightBalance(_ context.Context, _ int64, id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.holds, id)
	a.releases++
	return nil
}

type nativePoolUpstream struct {
	service.HTTPUpstream
	t          *testing.T
	admission  *nativePoolAdmission
	fail       bool
	accountIDs []int64
	urls       []string
}

func (u *nativePoolUpstream) Do(req *http.Request, _ string, id int64, _ int) (*http.Response, error) {
	u.accountIDs = append(u.accountIDs, id)
	u.urls = append(u.urls, req.URL.String())
	require.Equal(u.t, 1, u.admission.accountHeld, "forwarding must hold one account slot")
	require.Equal(u.t, 1, u.admission.userHeld, "forwarding must hold one user slot")
	u.admission.mu.Lock()
	held := len(u.admission.holds)
	u.admission.mu.Unlock()
	require.Equal(u.t, 1, held, "forwarding must retain the original balance reservation")
	body, err := io.ReadAll(req.Body)
	require.NoError(u.t, err)
	if strings.Contains(req.URL.Host, "generativelanguage.googleapis.com") {
		require.Equal(u.t, "hello", gjson.GetBytes(body, "contents.0.parts.0.text").String())
		if u.fail {
			return &http.Response{StatusCode: 400, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"synthetic invalid input","status":"INVALID_ARGUMENT"}}`))}, nil
		}
		payload := `{"candidates":[{"content":{"role":"model","parts":[{"text":"Gemini answer"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":0,"candidatesTokenCount":0}}`
		media := "application/json"
		if strings.Contains(req.URL.Path, "streamGenerateContent") {
			payload = "data: " + payload + "\n\n"
			media = "text/event-stream"
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{media}}, Body: io.NopCloser(strings.NewReader(payload))}, nil
	}
	// Let the wrong-provider path complete normally, so failure is a routing
	// assertion rather than an artificial parser or transport failure.
	payload := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_other\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[],\"usage\":{\"input_tokens\":0,\"output_tokens\":0}}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(payload))}, nil
}
func (u *nativePoolUpstream) DoWithTLS(r *http.Request, p string, id int64, n int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(r, p, id, n)
}

func TestCompositeGeminiResponsesNativeRoute(t *testing.T) {
	for _, tc := range []struct {
		name         string
		stream, fail bool
	}{{name: "json"}, {name: "sse", stream: true}, {name: "upstream_rejection", fail: true}} {
		t.Run(tc.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			const groupID int64 = 9550
			const geminiID int64 = 9551
			group := &service.Group{ID: groupID, Platform: service.PlatformComposite, Status: service.StatusActive, RateMultiplier: 1}
			user := &service.User{ID: 9553, Status: service.StatusActive, Balance: 100, Concurrency: 1}
			key := &service.APIKey{ID: 9554, UserID: user.ID, GroupID: &group.ID, Group: group, User: user, Status: service.StatusActive}
			repo := &nativePoolAccounts{}
			for i, p := range []string{service.PlatformGemini, service.PlatformAnthropic} {
				id := geminiID + int64(i)
				base := "https://generativelanguage.googleapis.com"
				if p == service.PlatformAnthropic {
					base = "https://anthropic-native-pool.test"
				}
				repo.accounts = append(repo.accounts, service.Account{ID: id, Name: p, Platform: p, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Concurrency: 1, Priority: i + 1,
					GroupIDs: []int64{groupID}, AccountGroups: []service.AccountGroup{{AccountID: id, GroupID: groupID, Priority: i + 1}},
					Credentials: map[string]any{"api_key": "synthetic-test-key", "base_url": base, "model_mapping": map[string]any{"gemini-3.1-pro": "gemini-3.1-pro"}},
				})
			}
			cfg := &config.Config{RunMode: config.RunModeStandard}
			cfg.Default.RateMultiplier = 1
			cfg.Gateway.MaxBodySize = 1 << 20
			cfg.Gateway.TextMaxBodySize = 1 << 20
			cfg.Gateway.MaxAccountSwitches = 1
			cfg.Billing.InflightReservation = config.InflightReservationConfig{Enabled: true, TTLSeconds: 60}
			admission := &nativePoolAdmission{holds: map[string]float64{}}
			upstream := &nativePoolUpstream{t: t, admission: admission, fail: tc.fail}
			groups := &nativePoolGroup{group: group}
			resolver := service.NewCompositeRouteResolver(nil)
			billing := service.NewBillingCacheService(admission, nil, nil, nil, nil, nil, cfg, nil)
			t.Cleanup(billing.Stop)
			concurrency := service.NewConcurrencyService(admission)
			pricing := service.NewBillingService(cfg, nil)
			price, err := pricing.GetModelPricing("gemini-3.1-pro")
			require.NoError(t, err)
			require.Greater(t, price.InputPricePerToken, 0.0, "fixture must trigger a real balance reservation")
			gateway := service.NewGatewayService(repo, groups, nil, nil, nil, nil, nil, nil, cfg, nil, concurrency, pricing, nil, billing, nil, upstream, &service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil, nil, resolver, nil, nil)
			gemini := service.NewGeminiMessagesCompatService(repo, groups, nil, nil, nil, nil, upstream, nil, cfg)
			h := &handler.Handlers{Gateway: handler.NewGatewayHandler(gateway, nil, gemini, nil, nil, concurrency, billing, nil, nil, nil, nil, nil, nil, cfg, nil), OpenAIGateway: &handler.OpenAIGatewayHandler{}, AsyncImage: handler.NewAsyncImageHandler(nil, nil)}
			router := gin.New()
			RegisterGatewayRoutes(router, h, middleware.APIKeyAuthMiddleware(func(c *gin.Context) {
				c.Set(string(middleware.ContextKeyAPIKey), key)
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: user.ID, Concurrency: 1})
				c.Next()
			}), nil, nil, nil, nil, resolver, cfg)
			body := `{"model":"gemini-3.1-pro","input":"hello","max_output_tokens":16,"store":false,"stream":false}`
			if tc.stream {
				body = strings.Replace(body, `"stream":false`, `"stream":true`, 1)
			}
			req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, []int64{geminiID}, upstream.accountIDs, "the available priority Gemini account must not be skipped: %s", rec.Body.String())
			require.Len(t, upstream.urls, 1)
			require.Contains(t, upstream.urls[0], "generativelanguage.googleapis.com/v1beta/models/gemini-3.1-pro:")
			if tc.fail {
				require.Equal(t, 400, rec.Code)
			} else {
				require.Equal(t, 200, rec.Code, rec.Body.String())
				require.Contains(t, rec.Body.String(), "Gemini answer")
			}
			require.Equal(t, 1, admission.accountAcquires)
			require.Zero(t, admission.accountHeld)
			require.Zero(t, admission.userHeld)
			admission.mu.Lock()
			defer admission.mu.Unlock()
			require.Equal(t, 1, admission.reserves)
			require.Equal(t, 1, admission.releases)
			require.Empty(t, admission.holds)
		})
	}
}
