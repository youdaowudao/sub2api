//go:build unit && !red_old

package routes

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type stagedVideoRouteKeys struct {
	service.APIKeyRepository
	keys map[string]*service.APIKey
}

func (r *stagedVideoRouteKeys) GetByKeyForAuth(_ context.Context, key string) (*service.APIKey, error) {
	if item := r.keys[key]; item != nil {
		copy := *item
		return &copy, nil
	}
	return nil, service.ErrAPIKeyNotFound
}

func (*stagedVideoRouteKeys) UpdateLastUsed(context.Context, int64, time.Time) error { return nil }

func newStagedVideoRoutes(t *testing.T, platform string, globalEnabled bool, accounts []service.Account) (*gin.Engine, *service.OpenAIGatewayService, *stagedVideoRouteKeys, *config.Config) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	group := allowlistGroup(platform, true, "gpt-5.4")
	group.ID = 7100
	group.Status = service.StatusActive
	group.Hydrated = true
	group.SubscriptionType = service.SubscriptionTypeStandard
	user := &service.User{ID: 901, Role: service.RoleUser, Status: service.StatusActive, Balance: 50, Concurrency: 4}
	owner := &service.APIKey{ID: 801, UserID: user.ID, Key: "sk-video-alice", Status: service.StatusActive, Group: group, GroupID: &group.ID, User: user}
	other := *owner
	other.ID, other.Key = 802, "sk-video-other"
	keys := &stagedVideoRouteKeys{keys: map[string]*service.APIKey{owner.Key: owner, other.Key: &other}}
	for i := range accounts {
		accounts[i].GroupIDs = []int64{group.ID}
	}
	accountRepo := &compositeDispatchAccountRepo{accounts: accounts}
	cfg := &config.Config{RunMode: config.RunModeStandard, Gateway: config.GatewayConfig{
		CodexVideoReadBridgeEnabled:  globalEnabled,
		MaxBodySize:                  1 << 20,
		TextMaxBodySize:              1 << 20,
		RequestBodyMemoryBudgetBytes: 1,
	}}
	apiKeys := service.NewAPIKeyService(keys, nil, nil, nil, nil, nil, cfg)
	gateway := service.NewOpenAIGatewayService(
		accountRepo, nil, nil, nil, nil, nil, nil, cfg, nil, nil, nil,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
	)
	t.Cleanup(gateway.CloseOpenAIWSPool)
	router := gin.New()
	RegisterGatewayRoutes(router, &handler.Handlers{
		Gateway:       &handler.GatewayHandler{},
		OpenAIGateway: handler.NewOpenAIGatewayHandler(gateway, nil, nil, apiKeys, nil, nil, nil, nil, cfg),
		AsyncImage:    handler.NewAsyncImageHandler(nil, nil),
	}, middleware.NewAPIKeyAuthMiddleware(apiKeys, nil, cfg), apiKeys, nil, nil, nil, nil, cfg)
	return router, gateway, keys, cfg
}

func TestGatewayVideoReadAccountOptInAllowsUploadWithGlobalDisabled(t *testing.T) {
	account := service.Account{
		ID: 501, Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
		Status: service.StatusActive, Schedulable: true,
		Credentials: map[string]any{"chatgpt_account_id": "video-test-account"},
	}
	for _, tc := range []struct {
		name        string
		extra       map[string]any
		accountType string
		want        int
	}{
		{"default_disabled", nil, service.AccountTypeOAuth, http.StatusNotFound},
		{"eligible_account_explicitly_enabled", map[string]any{service.CodexVideoReadBridgeExtraKey: true}, service.AccountTypeOAuth, http.StatusOK},
		{"api_key_account_ineligible", map[string]any{service.CodexVideoReadBridgeExtraKey: true}, service.AccountTypeAPIKey, http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := account
			candidate.Type, candidate.Extra = tc.accountType, tc.extra
			router, _, _, _ := newStagedVideoRoutes(t, service.PlatformComposite, false, []service.Account{candidate})
			for _, path := range []string{"/v1/files", "/files"} {
				w := httptest.NewRecorder()
				router.ServeHTTP(w, buildMultipartMP4Request(t, path, "sk-video-alice", routeTestMP4Bytes()))
				require.Equal(t, tc.want, w.Code, "%s: %s", path, w.Body.String())
				if tc.want == http.StatusOK {
					require.NotEmpty(t, gjson.GetBytes(w.Body.Bytes(), "id").String())
				}
			}
		})
	}
}

func TestGatewayVideoReadStagedDeleteChecksOwnerAndBypassesBilling(t *testing.T) {
	router, _, keys, cfg := newStagedVideoRoutes(t, service.PlatformComposite, true, nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, buildMultipartMP4Request(t, "/v1/files", "sk-video-alice", routeTestMP4Bytes()))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	fileID := gjson.GetBytes(w.Body.Bytes(), "id").String()
	require.NotEmpty(t, fileID)

	keys.keys["sk-video-alice"].User.Balance = 0
	for _, tc := range []struct {
		token, path string
		want        int
	}{
		{"", "/v1/files/", http.StatusUnauthorized},
		{"sk-video-other", "/files/", http.StatusNotFound},
		{"sk-video-alice", "/v1/files/", http.StatusOK},
		{"sk-video-alice", "/files/", http.StatusNotFound},
	} {
		if tc.token == "sk-video-alice" {
			cfg.Gateway.CodexVideoReadBridgeEnabled = false
		}
		req := httptest.NewRequest(http.MethodDelete, tc.path+fileID, nil)
		if tc.token != "" {
			req.Header.Set("Authorization", "Bearer "+tc.token)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		require.Equal(t, tc.want, w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	router.ServeHTTP(w, buildMultipartMP4Request(t, "/files", "sk-video-alice", routeTestMP4Bytes()))
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	require.Equal(t, "INSUFFICIENT_BALANCE", gjson.GetBytes(w.Body.Bytes(), "code").String())
}

func TestGatewayVideoReadKeepsOrdinaryModelAdmissionAndVideoKeyExpiry(t *testing.T) {
	router, _, keys, _ := newStagedVideoRoutes(t, service.PlatformOpenAI, true, nil)
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-5.4","input":"regular request"}`))
	req.Header.Set("Authorization", "Bearer sk-video-alice")
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	require.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())

	keys.keys["sk-video-alice"].Status = service.StatusAPIKeyExpired
	for _, path := range []string{"/v1/videos", "/v1/videos/task-id", "/v1/videos/task-id/content", "/videos"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer sk-video-alice")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		require.Equal(t, http.StatusForbidden, w.Code, "%s: %s", path, w.Body.String())
		require.Equal(t, "API_KEY_EXPIRED", gjson.GetBytes(w.Body.Bytes(), "code").String())
	}
}

func routeTestMP4Bytes() []byte {
	box := func(typ string, parts ...[]byte) []byte {
		joined := bytes.Join(parts, nil)
		out := make([]byte, 8, 8+len(joined))
		out = append(out, joined...)
		binary.BigEndian.PutUint32(out[:4], uint32(len(out)))
		copy(out[4:8], typ)
		return out
	}
	ftyp := box("ftyp", []byte("isom\x00\x00\x02\x00isommp42"))
	hdlr := box("hdlr", make([]byte, 8), []byte("vide"), make([]byte, 13))
	moov := box("moov", box("trak", box("mdia", hdlr)))
	mdat := box("mdat", bytes.Repeat([]byte{0x7E}, 256))
	return bytes.Join([][]byte{ftyp, moov, mdat}, nil)
}

func buildMultipartMP4Request(t *testing.T, path, bearerKey string, data []byte) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	require.NoError(t, writer.WriteField("purpose", "user_data"))
	part, err := writer.CreateFormFile("file", "demo.mp4")
	require.NoError(t, err)
	_, err = part.Write(data)
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	req := httptest.NewRequest(http.MethodPost, path, &buf)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if bearerKey != "" {
		req.Header.Set("Authorization", "Bearer "+bearerKey)
	}
	return req
}

func TestGatewayVideoReadFullMiddlewareChainStalledUploadTimeout(t *testing.T) {
	router, gateway, _, _ := newStagedVideoRoutes(t, service.PlatformComposite, true, nil)
	// No general body deadline is configured. The store's timeout runs through the ops writer.
	gateway.VideoStore().SetUploadTimeout(100 * time.Millisecond)

	srv := httptest.NewServer(router)
	defer srv.Close()

	pr, pw := io.Pipe()
	boundary := "stalledmiddlewareboundary"
	stopPipe := make(chan struct{})
	defer close(stopPipe)
	go func() {
		defer func() { _ = pw.Close() }()
		header := "--" + boundary + "\r\n" +
			"Content-Disposition: form-data; name=\"purpose\"\r\n\r\nuser_data\r\n" +
			"--" + boundary + "\r\n" +
			"Content-Disposition: form-data; name=\"file\"; filename=\"stalled.mp4\"\r\n" +
			"Content-Type: video/mp4\r\n\r\n"
		_, _ = pw.Write([]byte(header))
		<-stopPipe
	}()

	req, err := http.NewRequest(http.MethodPost, srv.URL+"/v1/files", pr)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer sk-video-alice")
	req.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)

	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{}}
	start := time.Now()
	resp, err := client.Do(req)
	if err == nil {
		bodyBytes, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		require.Equal(t, http.StatusRequestTimeout, resp.StatusCode, "%s", string(bodyBytes))
		require.Equal(t, "upload_timeout", gjson.GetBytes(bodyBytes, "error.code").String())
	}
	require.Less(t, time.Since(start), 2*time.Second, "stalled upload must terminate via forwarded SetReadDeadline")

	// Restore normal upload timeout and verify quota was refunded so a subsequent upload succeeds.
	gateway.VideoStore().SetUploadTimeout(2 * time.Minute)
	wNext := httptest.NewRecorder()
	router.ServeHTTP(wNext, buildMultipartMP4Request(t, "/v1/files", "sk-video-alice", routeTestMP4Bytes()))
	require.Equal(t, http.StatusOK, wNext.Code, "%s", wNext.Body.String())
}
