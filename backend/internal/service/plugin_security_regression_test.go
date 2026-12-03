package service

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	pluginv1 "github.com/Wei-Shaw/sub2api/pkg/pluginapi/v1"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
)

type pluginTokenRepository struct {
	PluginRepository
	installation *PluginInstallation
	listErr      error
}

func (r *pluginTokenRepository) List(context.Context) ([]*PluginInstallation, error) {
	if r.listErr != nil {
		return nil, r.listErr
	}
	if r.installation == nil {
		return nil, nil
	}
	copy := *r.installation
	return []*PluginInstallation{&copy}, nil
}

func (r *pluginTokenRepository) GetByID(context.Context, int64) (*PluginInstallation, error) {
	if r.installation == nil {
		return nil, errors.New("插件不存在")
	}
	copy := *r.installation
	return &copy, nil
}

type pluginTokenEncryptor struct{}

func (pluginTokenEncryptor) Encrypt(plaintext string) (string, error) {
	return "ENC:" + plaintext, nil
}

func (pluginTokenEncryptor) Decrypt(ciphertext string) (string, error) {
	if !strings.HasPrefix(ciphertext, "ENC:") {
		return "", errors.New("密文无效")
	}
	return strings.TrimPrefix(ciphertext, "ENC:"), nil
}

func TestPluginUIAssetTokenCanBeResolvedByAnotherInstance(t *testing.T) {
	repo := &pluginTokenRepository{installation: &PluginInstallation{ID: 42}}
	first := &PluginManager{repo: repo, encryptor: pluginTokenEncryptor{}}
	second := &PluginManager{repo: repo, encryptor: pluginTokenEncryptor{}}

	token, expires, err := first.CreateUIAssetToken(context.Background(), 42, 30*time.Minute)
	require.NoError(t, err)
	require.WithinDuration(t, time.Now().Add(30*time.Minute), expires, time.Second)

	pluginID, err := second.ResolveUIAssetToken(token)
	require.NoError(t, err)
	require.Equal(t, int64(42), pluginID)

	decoded, err := base64.RawURLEncoding.DecodeString(token)
	require.NoError(t, err)
	decoded[len(decoded)-1] ^= 1
	_, err = second.ResolveUIAssetToken(base64.RawURLEncoding.EncodeToString(decoded))
	require.Error(t, err)
}

func TestPluginUIAssetTokenRejectsOtherEncryptedPayloads(t *testing.T) {
	repo := &pluginTokenRepository{installation: &PluginInstallation{ID: 42}}
	manager := &PluginManager{repo: repo, encryptor: pluginTokenEncryptor{}}

	encrypted, err := manager.encryptor.Encrypt(`{"version":1,"plugin_id":42,"expires":4102444800}`)
	require.NoError(t, err)
	token := base64.RawURLEncoding.EncodeToString([]byte(encrypted))

	_, err = manager.ResolveUIAssetToken(token)
	require.ErrorContains(t, err, "会话无效")
}

func TestPluginReconcileFailsClosedWhenDesiredStateCannotBeRead(t *testing.T) {
	manager := &PluginManager{
		repo:               &pluginTokenRepository{listErr: errors.New("数据库不可用")},
		runtimes:           make(map[int64]*pluginRuntime),
		localInstallations: make(map[int64]*PluginInstallation),
	}

	err := manager.reconcileOnce(context.Background())
	require.ErrorContains(t, err, "读取插件启用状态")
	require.True(t, manager.ShouldRouteOpenAIOAuth(&Account{
		ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth,
	}))

	request, requestErr := http.NewRequestWithContext(context.Background(), http.MethodPost, "https://example.com/v1/responses", nil)
	require.NoError(t, requestErr)
	_, handled, routeErr := manager.RoundTripOpenAIOAuth(context.Background(), request, "", &Account{
		ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth,
	})
	require.True(t, handled)
	require.ErrorContains(t, routeErr, "插件不可用")
}

type normalizingPluginClient struct {
	pluginv1.TransportPluginClient
	normalized []byte
	applied    []byte
}

type pluginConfigRepository struct {
	PluginRepository
	installation *PluginInstallation
	encrypted    string
}

func (r *pluginConfigRepository) GetByID(context.Context, int64) (*PluginInstallation, error) {
	copy := *r.installation
	return &copy, nil
}

func (r *pluginConfigRepository) UpdateConfig(_ context.Context, _ int64, encrypted, expectedBinarySHA256 string) error {
	if expectedBinarySHA256 != r.installation.BinarySHA256 {
		return ErrPluginStateChanged
	}
	r.encrypted = encrypted
	return nil
}

func (c *normalizingPluginClient) ValidateConfig(context.Context, *pluginv1.ValidateConfigRequest, ...grpc.CallOption) (*pluginv1.ValidateConfigResponse, error) {
	return &pluginv1.ValidateConfigResponse{Valid: true, NormalizedConfigJson: c.normalized}, nil
}

func (c *normalizingPluginClient) ApplyConfig(_ context.Context, request *pluginv1.ApplyConfigRequest, _ ...grpc.CallOption) (*pluginv1.ApplyConfigResponse, error) {
	c.applied = append([]byte(nil), request.ConfigJson...)
	return &pluginv1.ApplyConfigResponse{Applied: true}, nil
}

func TestPluginRuntimeReturnsAndAppliesNormalizedConfig(t *testing.T) {
	client := &normalizingPluginClient{normalized: []byte(`{"z":2,"a":1}`)}
	runtime := &pluginRuntime{api: client}

	normalized, err := runtime.validateAndApplyNormalizedConfig(context.Background(), []byte(`{"input":true}`))
	require.NoError(t, err)
	require.JSONEq(t, `{"a":1,"z":2}`, string(normalized))
	require.Equal(t, normalized, client.applied)
}

func TestPluginRuntimeRejectsInvalidNormalizedConfig(t *testing.T) {
	client := &normalizingPluginClient{normalized: []byte(`{"broken"`)}
	runtime := &pluginRuntime{api: client}

	_, err := runtime.validateAndApplyNormalizedConfig(context.Background(), []byte(`{}`))
	require.ErrorContains(t, err, "规范化配置")
	require.Empty(t, client.applied)
}

func TestPluginManagerPersistsPluginNormalizedConfig(t *testing.T) {
	installation := &PluginInstallation{ID: 9, BinarySHA256: strings.Repeat("a", 64)}
	repo := &pluginConfigRepository{installation: installation}
	client := &normalizingPluginClient{normalized: []byte(`{"timeout":30,"enabled":true}`)}
	manager := &PluginManager{
		repo: repo, encryptor: pluginTokenEncryptor{},
		runtimes: map[int64]*pluginRuntime{9: {installation: installation, api: client}},
	}

	saved, err := manager.SaveConfig(context.Background(), 9, []byte(`{"enabled":false}`))
	require.NoError(t, err)
	require.JSONEq(t, `{"enabled":true,"timeout":30}`, string(saved))
	plaintext, err := (pluginTokenEncryptor{}).Decrypt(repo.encrypted)
	require.NoError(t, err)
	require.JSONEq(t, string(saved), plaintext)
}

func TestPluginRequestSentErrorDoesNotFailOver(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	account := &Account{ID: 7, Name: "oauth", Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	transportErr := &PluginTransportError{Code: "UPSTREAM_EOF", Message: "eof", RequestSent: true}

	result := (&OpenAIGatewayService{}).handleOpenAIUpstreamTransportError(context.Background(), c, account, transportErr, true)

	require.Same(t, transportErr, result)
	var failover *UpstreamFailoverError
	require.False(t, errors.As(result, &failover))
}

func TestPluginRPCAmbiguityPreventsReplayAfterMetadataDelivery(t *testing.T) {
	err := normalizePluginRPCError(context.Background(), "接收插件响应头", errors.New("连接已断开"), true)
	var transportErr *PluginTransportError
	require.ErrorAs(t, err, &transportErr)
	require.True(t, transportErr.RequestSent)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	account := &Account{ID: 12, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	result := (&OpenAIGatewayService{}).handleOpenAIUpstreamTransportError(context.Background(), c, account, err, true)
	require.Same(t, err, result)
}

func TestPluginRPCFailureBeforeStreamCreationAllowsFailover(t *testing.T) {
	err := normalizePluginRPCError(context.Background(), "创建插件转发流", errors.New("连接失败"), false)
	var transportErr *PluginTransportError
	require.ErrorAs(t, err, &transportErr)
	require.False(t, transportErr.RequestSent)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	account := &Account{ID: 13, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	result := (&OpenAIGatewayService{}).handleOpenAIUpstreamTransportError(context.Background(), c, account, err, true)
	var failover *UpstreamFailoverError
	require.ErrorAs(t, result, &failover)
}

func TestNormalizePluginRPCErrorPreservesCallerCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := normalizePluginRPCError(ctx, "接收响应", errors.New("rpc error: code = Canceled"), true)
	require.ErrorIs(t, err, context.Canceled)
}

// A caller deadline can pass before the context timer publishes Err().
type pluginRPCPendingDeadlineContext struct {
	context.Context
	deadline time.Time
}

func (c pluginRPCPendingDeadlineContext) Deadline() (time.Time, bool) {
	return c.deadline, true
}

func TestNormalizePluginRPCErrorHandlesPendingDeadline(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, test := range []struct {
		name        string
		hasDeadline bool
		expired     bool
		requestSent bool
	}{
		{name: "elapsed_after_delivery", hasDeadline: true, expired: true, requestSent: true},
		{name: "future_after_delivery", hasDeadline: true, requestSent: true},
		{name: "unbounded_after_delivery", requestSent: true},
		{name: "elapsed_before_delivery", hasDeadline: true, expired: true},
		{name: "future_before_delivery", hasDeadline: true},
		{name: "unbounded_before_delivery"},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			if test.hasDeadline {
				deadline := time.Now().Add(time.Hour)
				if test.expired {
					deadline = time.Now().Add(-time.Second)
				}
				ctx = pluginRPCPendingDeadlineContext{Context: ctx, deadline: deadline}
			}
			require.NoError(t, ctx.Err())
			err := normalizePluginRPCError(ctx, "接收插件响应头", errors.New("连接已断开"), test.requestSent)
			if test.expired && test.requestSent {
				require.ErrorIs(t, err, context.DeadlineExceeded)
			} else {
				require.NotErrorIs(t, err, context.DeadlineExceeded)
			}
			var transportErr *PluginTransportError
			require.ErrorAs(t, err, &transportErr)
			require.Equal(t, "PLUGIN_RPC_ERROR", transportErr.Code)
			require.Equal(t, test.requestSent, transportErr.RequestSent)

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			account := &Account{ID: 42, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
			result := (&OpenAIGatewayService{}).handleOpenAIUpstreamTransportError(ctx, c, account, err, true)
			var failover *UpstreamFailoverError
			if test.requestSent {
				require.Same(t, err, result)
				require.False(t, errors.As(result, &failover))
			} else {
				require.ErrorAs(t, result, &failover)
			}
		})
	}
}

func TestPluginStartingStateUsesBoundedCrashRecoveryWindow(t *testing.T) {
	manager := &PluginManager{cfg: &config.Config{Plugins: config.PluginConfig{StartTimeoutSeconds: 15}}}

	require.False(t, manager.startingStateExpired(&PluginInstallation{UpdatedAt: time.Now().Add(-30 * time.Second)}))
	require.True(t, manager.startingStateExpired(&PluginInstallation{UpdatedAt: time.Now().Add(-2 * time.Minute)}))
}

// The real runtime handles the plugin protocol over this synthetic first-frame
// stream. The body sender still runs and completes as in production.
type groupProbeFirstFramePluginClient struct {
	pluginv1.TransportPluginClient
	stream *groupProbeFirstFramePluginStream
}

func (c *groupProbeFirstFramePluginClient) Forward(context.Context, ...grpc.CallOption) (pluginv1.TransportPlugin_ForwardClient, error) {
	return c.stream, nil
}

type groupProbeFirstFramePluginStream struct {
	pluginv1.TransportPlugin_ForwardClient
	done        chan struct{}
	started     bool
	requestSent bool
	recvErr     error
}

func (s *groupProbeFirstFramePluginStream) Send(frame *pluginv1.ForwardRequest) error {
	if frame.GetStart() != nil {
		s.started = true
	}
	return nil
}

func (s *groupProbeFirstFramePluginStream) CloseSend() error {
	close(s.done)
	return nil
}

func (s *groupProbeFirstFramePluginStream) Recv() (*pluginv1.ForwardResponse, error) {
	<-s.done
	if s.recvErr != nil {
		return nil, s.recvErr
	}
	return &pluginv1.ForwardResponse{Frame: &pluginv1.ForwardResponse_Error{
		Error: &pluginv1.ForwardResponseError{Code: "SYNTHETIC_PLUGIN_FAILURE", Message: "synthetic first frame", RequestSent: s.requestSent},
	}}, nil
}

func TestGroupProbePluginFirstErrorFrameOnlyRetractsConfirmedUnsentDispatch(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		requestSent, history bool
		recvErr              error
	}{
		{name: "unsent"},
		{name: "unsent-after-real-attempt", history: true},
		{name: "sent", requestSent: true},
		{name: "unknown-recv", recvErr: errors.New("synthetic interrupted receive")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var events []GroupProbeAttempt
			trace := NewGroupProbeTrace(&Group{ID: 1}, "admin-test", func(row GroupProbeAttempt) { events = append(events, row) })
			ctx := WithGroupProbeTrace(context.Background(), trace)
			account := &Account{ID: 2, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
			if tc.history {
				trace.BeginForward(&Account{ID: 1, Platform: PlatformOpenAI})
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.invalid/v1/responses", strings.NewReader(`{"model":"gpt-4o","input":"hi"}`))
				require.NoError(t, err)
				finish, err := BeginGroupProbeHTTPAttempt(req, "")
				require.NoError(t, err)
				finish(&http.Response{StatusCode: http.StatusTooManyRequests}, nil)
				trace.CompleteForward(1, "gpt-4o", errors.New("busy"))
			}
			trace.BeginForward(account)
			run := func(ctx context.Context) error {
				stream := &groupProbeFirstFramePluginStream{done: make(chan struct{}), requestSent: tc.requestSent, recvErr: tc.recvErr}
				runtime := &pluginRuntime{api: &groupProbeFirstFramePluginClient{stream: stream}}
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.invalid/v1/responses", strings.NewReader(`{"model":"gpt-5.1","input":"hi"}`))
				require.NoError(t, err)
				resp, err := runtime.roundTrip(ctx, req, "", account)
				require.Nil(t, resp)
				require.True(t, stream.started)
				return err
			}
			err := run(ctx)
			rows, _ := trace.Snapshot()
			if !tc.requestSent && tc.recvErr == nil {
				require.ErrorIs(t, err, ErrGroupProbeLocalGuard)
				require.Contains(t, trace.BlockedReason(), "no upstream request was sent")
				if tc.history {
					require.Len(t, rows, 1)
					require.Equal(t, int64(1), rows[0].AccountID)
					require.Equal(t, "failed", rows[0].Status)
				} else {
					require.Empty(t, rows)
				}
				require.Equal(t, "not_sent", events[len(events)-1].Status, "the provisional SSE row must be removed")
			} else {
				require.Error(t, err)
				require.False(t, IsGroupProbeLocalGuard(err))
				require.Empty(t, trace.BlockedReason())
				require.Len(t, rows, 1)
				require.Equal(t, "transport_unconfirmed", rows[0].Status)
			}
			// Ordinary customers still receive the original typed plugin error,
			// even when that error reports a proven unsent upstream request.
			err = run(context.Background())
			require.False(t, IsGroupProbeLocalGuard(err))
			if tc.recvErr == nil {
				var transportErr *PluginTransportError
				require.ErrorAs(t, err, &transportErr)
				require.Equal(t, tc.requestSent, transportErr.RequestSent)
				require.Equal(t, "SYNTHETIC_PLUGIN_FAILURE", transportErr.Code)
			} else {
				require.Error(t, err)
			}
		})
	}
}
