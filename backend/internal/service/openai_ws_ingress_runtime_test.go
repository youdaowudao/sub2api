//go:build unit

package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func testWSIngressCfg() *config.Config {
	cfg := &config.Config{}
	cfg.Gateway.RequestBodyMemoryBudgetBytes = 3 << 30
	cfg.Gateway.RequestBodyMemoryDetectedLimitBytes = 12 << 30
	cfg.Gateway.RequestBodyMemoryAutoBudgetBytes = 3 << 30
	cfg.Gateway.RequestBodyMemoryBudgetAuto = true
	cfg.Gateway.OpenAIWS.ClientReadLimitBytes = 64 << 20
	cfg.Gateway.OpenAIWS.ClientFirstMessageTimeoutSeconds = 120
	cfg.Gateway.OpenAIWS.MaxIngressConnectionsPerAPIKey = 64
	return cfg
}

func TestWSIngressRuntimeSettingsSaveAndRefresh(t *testing.T) {
	ctx := context.Background()
	cfg := testWSIngressCfg()
	gateway := &OpenAIGatewayService{cfg: cfg}
	budget := gateway.RequestBodyMemoryBudget()
	repo := newRuntimeSettingRepoStub()
	ops := &OpsService{cfg: cfg, settingRepo: repo, openAIGatewayService: gateway}
	ops.initRuntimeSettings(ctx)
	require.Equal(t, 1, repo.getMultipleCalls)
	before := gateway.WSIngressAdmissionConfig(cfg)
	require.True(t, before.Enabled)
	beforeCtx := WithWSIngressConfig(ctx, before)
	disabled := false
	b := int64(4 << 30)
	l := int64(32 << 20)
	timeout, n := 30, 32
	o := WSIngressOverrides{Enabled: &disabled, BudgetMode: "manual", BudgetBytes: &b,
		FirstMessageTimeoutSeconds: &timeout, ClientReadLimitBytes: &l, MaxIngressConnectionsPerAPIKey: &n}
	view, err := ops.SaveWSIngressSettings(ctx, o)
	require.NoError(t, err)
	require.Equal(t, 1, repo.setCalls)
	require.Equal(t, 1, repo.getMultipleCalls)
	require.False(t, view.Effective.Enabled)
	require.Equal(t, 30, view.Effective.FirstMessageTimeoutSeconds)
	require.Equal(t, 32, view.Effective.MaxIngressConnectionsPerAPIKey)
	require.Equal(t, b, budget.Snapshot().Limit)
	require.Same(t, budget, gateway.RequestBodyMemoryBudget())
	require.Equal(t, int64(64<<20), WSIngressReadLimit(beforeCtx, cfg))
	require.Equal(t, l, WSIngressReadLimit(WithWSIngressConfig(ctx, gateway.WSIngressAdmissionConfig(cfg)), cfg))
	for range 3 {
		status, err := ops.WSIngressRuntimeStatus()
		require.NoError(t, err)
		require.False(t, status.Enabled)
		require.Equal(t, b, status.BudgetTotalBytes)
		require.Equal(t, b/2, status.WSBudgetLimitBytes)
	}
	require.Equal(t, 1, repo.getMultipleCalls)
	require.Zero(t, repo.getValueCalls)
	_, err = ops.SaveWSIngressSettings(ctx, o)
	require.NoError(t, err)
	require.Equal(t, 1, repo.setCalls, "unchanged ready settings must not write")
	ops.SetMonitoringEnabled(false)
	ops.storeAdvancedSettingsSnapshot(defaultOpsAdvancedSettings())
	require.False(t, gateway.WSIngressAdmissionConfig(cfg).Enabled)
	require.NoError(t, ops.RefreshRuntimeSettings(ctx))
	require.Equal(t, 2, repo.getMultipleCalls)
	require.False(t, gateway.WSIngressAdmissionConfig(cfg).Enabled)
	repo.setFn = func(string, string) error { return errors.New("fixture unavailable") }
	_, err = ops.SaveWSIngressSettings(ctx, WSIngressOverrides{BudgetMode: "inherit"})
	require.Error(t, err)
	require.False(t, gateway.WSIngressAdmissionConfig(cfg).Enabled)
	require.Equal(t, b, budget.Snapshot().Limit)
}

func TestWSIngressRuntimeDegradedSameValueRepair(t *testing.T) {
	ctx := context.Background()
	cfg := testWSIngressCfg()
	gateway := &OpenAIGatewayService{cfg: cfg}
	repo := newRuntimeSettingRepoStub()
	repo.values[SettingKeyWSIngressSettings] = "{invalid"
	ops := &OpsService{settingRepo: repo, cfg: cfg, openAIGatewayService: gateway}
	ops.initRuntimeSettings(ctx)
	require.False(t, gateway.WSIngressAdmissionConfig(cfg).Enabled)
	require.Equal(t, "degraded", gateway.WSIngressConfigView().ConfigState)
	require.Equal(t, int64(3<<30), gateway.RequestBodyMemoryBudget().Snapshot().Limit)
	_, err := ops.SaveWSIngressSettings(ctx, WSIngressOverrides{BudgetMode: "inherit"})
	require.NoError(t, err)
	require.Equal(t, 1, repo.setCalls)
	require.True(t, gateway.WSIngressAdmissionConfig(cfg).Enabled)
	repo.values[SettingKeyWSIngressSettings] = "{}"
	require.NoError(t, ops.RefreshRuntimeSettings(ctx))
	repo.values[SettingKeyWSIngressSettings] = "{bad"
	require.Error(t, ops.RefreshRuntimeSettings(ctx))
	require.True(t, gateway.WSIngressAdmissionConfig(cfg).Enabled, "retain last valid live config")
	require.Equal(t, "degraded", gateway.WSIngressConfigView().ConfigState)
}

func TestWSIngressRuntimeConfigValidation(t *testing.T) {
	cfg := testWSIngressCfg()
	ctx := context.Background()
	gateway := &OpenAIGatewayService{cfg: cfg}
	repo := newRuntimeSettingRepoStub()
	ops := &OpsService{settingRepo: repo, cfg: cfg, openAIGatewayService: gateway}
	ops.initRuntimeSettings(ctx)
	bad := int64(9 << 30)
	_, err := ops.SaveWSIngressSettings(ctx, WSIngressOverrides{BudgetMode: "manual", BudgetBytes: &bad})
	require.ErrorIs(t, err, ErrWSIngressSettingsInvalid)
	require.Zero(t, repo.setCalls)
	for _, raw := range []string{"null", "{}", `{"enabled":false,"budget_mode":"inherit","budget_bytes":null,"first_message_timeout_seconds":null,"client_read_limit_bytes":null,"max_ingress_connections_per_api_key":null,"extra":1}`} {
		_, err := DecodeWSIngressOverrides([]byte(raw), true)
		require.Error(t, err)
	}
	_, err = DecodeWSIngressOverrides([]byte(`{"Enabled":false}`), false)
	require.Error(t, err)
	valid := `{"enabled":null,"budget_mode":"inherit","budget_bytes":null,"first_message_timeout_seconds":30,"client_read_limit_bytes":null,"max_ingress_connections_per_api_key":null}`
	decoded, err := DecodeWSIngressOverrides([]byte(valid), true)
	require.NoError(t, err)
	require.Equal(t, 30, *decoded.FirstMessageTimeoutSeconds)
	cfg0 := testWSIngressCfg()
	cfg0.Gateway.RequestBodyMemoryBudgetBytes = 0
	cfg0.Gateway.OpenAIWS.MaxIngressConnectionsPerAPIKey = 0
	_, err = resolveWSIngressConfig(cfg0, WSIngressOverrides{BudgetMode: "auto"})
	require.Error(t, err)
	n := 64
	_, err = resolveWSIngressConfig(cfg0, WSIngressOverrides{BudgetMode: "inherit", MaxIngressConnectionsPerAPIKey: &n})
	require.Error(t, err)
	v, err := resolveWSIngressConfig(cfg0, WSIngressOverrides{BudgetMode: "inherit"})
	require.NoError(t, err)
	require.Zero(t, v.Effective.BudgetBytes)
	require.Zero(t, v.Effective.MaxIngressConnectionsPerAPIKey)
}

func TestWSIngressRuntimeConnectionCountsAndBudgetRejection(t *testing.T) {
	cfg := testWSIngressCfg()
	gateway := &OpenAIGatewayService{cfg: cfg}
	first, closed := gateway.TrackWSIngressConnection()
	status, err := gateway.WSIngressRuntimeStatus()
	require.NoError(t, err)
	require.Equal(t, int64(1), status.OpenConnections)
	require.Equal(t, int64(1), status.WaitingFirstMessage)
	first()
	first()
	status, err = gateway.WSIngressRuntimeStatus()
	require.NoError(t, err)
	require.Zero(t, status.WaitingFirstMessage)
	require.Equal(t, int64(1), status.OpenConnections)
	closed()
	closed()
	ctx, done := httputil.WithRequestBodyMemoryBudget(context.Background(), gateway.RequestBodyMemoryBudget())
	defer done()
	require.ErrorIs(t, httputil.ReserveRequestBodyMemory(ctx, 4<<30), httputil.ErrRequestBodyMemoryBudget)
	ws, wsDone, err := httputil.BeginWSRequestBodyMemory(ctx, 64<<20)
	require.NoError(t, err)
	defer wsDone()
	require.ErrorIs(t, httputil.ReserveRequestBodyMemory(ws, 2<<30), httputil.ErrRequestBodyMemoryBudget)
	status, err = gateway.WSIngressRuntimeStatus()
	require.NoError(t, err)
	require.Equal(t, uint64(1), status.WSBudgetDeniedTotal)
	require.Zero(t, status.OpenConnections)
	wsDone()
	status, err = gateway.WSIngressRuntimeStatus()
	require.NoError(t, err)
	require.Zero(t, status.BudgetUsedBytes)
}

func TestBodyMemoryBudgetSetLimitDrainsExistingOwners(t *testing.T) {
	budget := httputil.NewBodyMemoryBudget(8 << 20)
	httpCtx, httpDone := httputil.WithRequestBodyMemoryBudget(context.Background(), budget)
	defer httpDone()
	wsCtx, wsDone, err := httputil.BeginWSRequestBodyMemory(httpCtx, 64)
	require.NoError(t, err)
	defer wsDone()
	require.NoError(t, httputil.ReserveRequestBodyMemory(wsCtx, 3<<20))
	require.NoError(t, httputil.ReserveRequestBodyMemory(httpCtx, 2<<20))
	used := budget.Snapshot()
	require.True(t, budget.SetLimit(4<<20))
	require.Equal(t, used.Used, budget.Snapshot().Used)
	require.Equal(t, used.WSUsed, budget.Snapshot().WSUsed)
	require.ErrorIs(t, httputil.ReserveRequestBodyMemory(httpCtx, 1), httputil.ErrRequestBodyMemoryBudget)
	require.Zero(t, budget.Snapshot().WSDenied)
	require.ErrorIs(t, httputil.ReserveRequestBodyMemory(wsCtx, 1), httputil.ErrRequestBodyMemoryBudget)
	require.Equal(t, uint64(1), budget.Snapshot().WSDenied)
	require.False(t, budget.SetLimit(0))
	wsDone()
	require.NoError(t, httputil.ReserveRequestBodyMemory(httpCtx, 1))
	httpDone()
	require.Zero(t, budget.Snapshot().Used)
	require.Zero(t, budget.Snapshot().WSUsed)
	require.False(t, httputil.NewBodyMemoryBudget(0).SetLimit(1))
}

type wsIngressBlockingRepo struct {
	*runtimeSettingRepoStub
	entered chan struct{}
	release chan struct{}
	fail    bool
}

func (r *wsIngressBlockingRepo) GetMultiple(ctx context.Context, keys []string) (map[string]string, error) {
	if r.fail {
		return nil, errors.New("fixture database unavailable")
	}
	values, err := r.runtimeSettingRepoStub.GetMultiple(ctx, keys)
	if r.entered != nil {
		close(r.entered)
		<-r.release
	}
	return values, err
}

func TestWSIngressRuntimeColdReadFailureAndConcurrentPublication(t *testing.T) {
	ctx := context.Background()
	cfg := testWSIngressCfg()
	gateway := &OpenAIGatewayService{cfg: cfg}
	repo := &wsIngressBlockingRepo{runtimeSettingRepoStub: newRuntimeSettingRepoStub(), fail: true}
	ops := &OpsService{cfg: cfg, settingRepo: repo, openAIGatewayService: gateway}
	ops.initRuntimeSettings(ctx)
	require.False(t, gateway.WSIngressAdmissionConfig(cfg).Enabled)
	require.Equal(t, "degraded", gateway.WSIngressConfigView().ConfigState)
	repo.fail = false
	require.NoError(t, ops.RefreshRuntimeSettings(ctx))
	repo.entered, repo.release = make(chan struct{}), make(chan struct{})
	refreshed := make(chan error, 1)
	go func() { refreshed <- ops.RefreshRuntimeSettings(ctx) }()
	<-repo.entered
	saved := make(chan error, 1)
	b := int64(4 << 30)
	go func() {
		_, err := ops.SaveWSIngressSettings(ctx, WSIngressOverrides{BudgetMode: "manual", BudgetBytes: &b})
		saved <- err
	}()
	// A stale refresh has read the old row but has not completed publication.
	// Its shared cold-path lock must prevent the save from publishing first.
	select {
	case err := <-saved:
		close(repo.release)
		t.Fatalf("save escaped cold lock: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(repo.release)
	require.NoError(t, <-refreshed)
	require.NoError(t, <-saved)
	require.Equal(t, b, gateway.WSIngressAdmissionConfig(cfg).BudgetBytes)
	require.Equal(t, b, gateway.RequestBodyMemoryBudget().Snapshot().Limit)
	savedOverride, err := DecodeWSIngressOverrides([]byte(repo.values[SettingKeyWSIngressSettings]), true)
	require.NoError(t, err)
	require.Equal(t, b, *savedOverride.BudgetBytes)
	// Exercise concurrent business accounting & status against actual budget changes.
	var wg sync.WaitGroup
	wg.Add(2)
	readDone := make(chan error, 1)
	go func() {
		defer wg.Done()
		for range 100 {
			request, done := httputil.WithRequestBodyMemoryBudget(ctx, gateway.RequestBodyMemoryBudget())
			ws, release, err := httputil.BeginWSRequestBodyMemory(request, 64<<20)
			if err == nil {
				err = httputil.ReserveRequestBodyMemory(ws, 4096)
				release()
			}
			done()
			if err != nil {
				readDone <- err
				return
			}
			if _, err = gateway.WSIngressRuntimeStatus(); err != nil {
				readDone <- err
				return
			}
		}
		readDone <- nil
	}()
	writeDone := make(chan error, 1)
	go func() {
		defer wg.Done()
		for i := range 100 {
			n := int64(3<<30) + int64(i%2)*(1<<30)
			if _, err := ops.SaveWSIngressSettings(ctx, WSIngressOverrides{BudgetMode: "manual", BudgetBytes: &n}); err != nil {
				writeDone <- err
				return
			}
		}
		writeDone <- nil
	}()
	wg.Wait()
	require.NoError(t, <-readDone)
	require.NoError(t, <-writeDone)
	require.Zero(t, gateway.RequestBodyMemoryBudget().Snapshot().Used)
}

// Exercise later real client messages in every proxy mode. Keep the deployed
// L deliberately smaller than the old connection's runtime override, so a
// regression to a cfg lookup (or a fresh settings lookup) fails the second turn.
func TestWSIngressRuntimeFrozenLimitAcrossProxyModes(t *testing.T) {
	for _, mode := range []string{OpenAIWSIngressModeCtxPool, OpenAIWSIngressModeHTTPBridge, OpenAIWSIngressModePassthrough} {
		t.Run(mode, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cfg := passthroughLifecycleConfig()
			cfg.Gateway.RequestBodyMemoryBudgetBytes = 1 << 30
			cfg.Gateway.OpenAIWS.ClientReadLimitBytes = 1 << 20
			cfg.Gateway.OpenAIWS.MaxConnsPerAccount = 2
			cfg.Gateway.OpenAIWS.MaxIdlePerAccount = 2
			cfg.Gateway.OpenAIWS.QueueLimitPerConn = 8
			cfg.Gateway.OpenAIWS.IngressInterTurnIdleTimeoutSeconds = 10
			cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 10
			cfg.Gateway.OpenAIFirstOutputTimeoutSeconds = 10
			account := passthroughLifecycleAccount()
			account.Extra["openai_apikey_responses_websockets_v2_mode"] = mode
			upstream := newStagedPassthroughConn()
			gateway := newPassthroughLifecycleService(cfg, upstream)
			gateway.openaiWSStateStore = NewOpenAIWSStateStore(nil)
			const firstEvent = `{"type":"response.completed","response":{"id":"resp_first","model":"gpt-5.1","usage":{"input_tokens":1,"output_tokens":1}}}`
			const secondEvent = `{"type":"response.completed","response":{"id":"resp_second","model":"gpt-5.1","usage":{"input_tokens":1,"output_tokens":1}}}`
			if mode == OpenAIWSIngressModeCtxPool {
				pool := newOpenAIWSConnPool(cfg)
				pool.setClientDialerForTest(&openAIWSQueueDialer{conns: []openAIWSClientConn{&openAIWSCaptureConn{events: [][]byte{[]byte(firstEvent), []byte(secondEvent)}}}})
				gateway.openaiWSPool = pool
				defer pool.Close()
			}
			if mode == OpenAIWSIngressModeHTTPBridge {
				ready := make(chan struct{})
				close(ready)
				gateway.httpUpstream = &httpBridgeIsolationUpstream{ctx: ctx, firstRelease: ready}
			}
			repo := newRuntimeSettingRepoStub()
			ops := &OpsService{cfg: cfg, settingRepo: repo, openAIGatewayService: gateway}
			ops.initRuntimeSettings(ctx)
			oldLimit, newLimit := int64(2<<20), int64(1<<20)
			_, err := ops.SaveWSIngressSettings(ctx, WSIngressOverrides{BudgetMode: "inherit", ClientReadLimitBytes: &oldLimit})
			require.NoError(t, err)
			done := make(chan error, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				err := func() error {
					mem, release := httputil.WithRequestBodyMemoryBudget(ctx, gateway.RequestBodyMemoryBudget())
					defer release()
					snap := gateway.WSIngressAdmissionConfig(cfg)
					mem = WithWSIngressConfig(mem, snap)
					ws, wsDone, err := httputil.BeginWSRequestBodyMemory(mem, snap.ClientReadLimitBytes)
					if err != nil {
						return err
					}
					defer wsDone()
					conn, err := coderws.Accept(w, r, nil)
					if err != nil {
						return err
					}
					defer conn.CloseNow()
					conn.SetReadLimit(snap.ClientReadLimitBytes)
					_, first, owner, err := ReadOpenAIWSClientMessageWithBodyMemory(ws, ws, snap.ClientReadLimitBytes, conn, 5*time.Second, coderws.StatusPolicyViolation, "missing first message")
					if err != nil {
						return err
					}
					defer owner.Drop()
					proxyCtx := httputil.WithWSBodyMemorySource(ws, owner)
					c, _ := gin.CreateTestContext(httptest.NewRecorder())
					c.Request = r.Clone(proxyCtx)
					return gateway.ProxyResponsesWebSocketFromClient(proxyCtx, c, conn, account, "fixture-only", first, nil)
				}()
				done <- err
			}))
			defer server.Close()
			conn, _, err := coderws.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
			require.NoError(t, err)
			defer conn.CloseNow()
			write := func(payload string) {
				t.Helper()
				require.NoError(t, conn.Write(ctx, coderws.MessageText, []byte(payload)))
			}
			complete := func() {
				t.Helper()
				for {
					_, frame, e := conn.Read(ctx)
					require.NoError(t, e)
					if gjson.GetBytes(frame, "type").String() == "response.completed" {
						return
					}
				}
			}
			write(`{"type":"response.create","model":"gpt-5.1","stream":false,"input":"first"}`)
			if mode == OpenAIWSIngressModePassthrough {
				requirePassthroughUpstreamWrite(t, upstream, time.Second)
				upstream.Send(firstEvent)
			}
			complete()
			_, err = ops.SaveWSIngressSettings(ctx, WSIngressOverrides{BudgetMode: "inherit", ClientReadLimitBytes: &newLimit})
			require.NoError(t, err)
			require.Equal(t, newLimit, gateway.WSIngressAdmissionConfig(cfg).ClientReadLimitBytes)
			payload := `{"type":"response.create","model":"gpt-5.1","stream":false,"input":"second","instructions":"` + strings.Repeat("x", int(newLimit)) + `"}`
			require.Greater(t, int64(len(payload)), newLimit)
			require.Less(t, int64(len(payload)), oldLimit)
			write(payload)
			if mode == OpenAIWSIngressModePassthrough {
				frame := requirePassthroughUpstreamWrite(t, upstream, 3*time.Second)
				require.Greater(t, int64(len(frame)), newLimit)
				upstream.Send(secondEvent)
			}
			complete()
			require.NoError(t, conn.Close(coderws.StatusNormalClosure, "done"))
			select {
			case err := <-done:
				require.NoError(t, err)
			case <-ctx.Done():
				t.Fatal("old session did not finish")
			}
			require.Zero(t, gateway.RequestBodyMemoryBudget().Snapshot().Used)
		})
	}
}

// This exercises the existing settings entry through the persisted JSON
// protocol so the old implementation fails the same business assertion.
func TestWSIngressIndependentBudgetsAndLargeMessage(t *testing.T) {
	ctx := context.Background()
	cfg := testWSIngressCfg()
	gateway := &OpenAIGatewayService{cfg: cfg}
	ops := &OpsService{settingRepo: newRuntimeSettingRepoStub(), cfg: cfg, openAIGatewayService: gateway}
	raw := []byte(`{"enabled":null,"budget_mode":"manual","budget_bytes":6442450944,"ws_budget_bytes":4831838208,"ws_connection_budget_bytes":1610612736,"ws_user_budget_bytes":2415919104,"first_message_timeout_seconds":null,"client_read_limit_bytes":268435456,"max_ingress_connections_per_api_key":null,"key_connection_follow_user_concurrency":true}`)
	overrides, err := DecodeWSIngressOverrides(raw, true)
	require.NoError(t, err)
	view, err := ops.SaveWSIngressSettings(ctx, overrides)
	require.NoError(t, err)
	require.Equal(t, int64(6<<30), view.Effective.BudgetBytes)
	require.Equal(t, int64(256<<20), view.Effective.ClientReadLimitBytes)
	status, err := ops.WSIngressRuntimeStatus()
	require.NoError(t, err)
	require.Equal(t, int64(4608<<20), status.WSBudgetLimitBytes)
	encoded, err := json.Marshal(status)
	require.NoError(t, err)
	require.Equal(t, int64(1536<<20), gjson.GetBytes(encoded, "ws_connection_budget_limit_bytes").Int())
	require.Equal(t, int64(2304<<20), gjson.GetBytes(encoded, "ws_user_budget_limit_bytes").Int())
}

// Reserve against the actual default gateway ledger without allocating a
// huge buffer. One connection must never be able to claim this 800 MiB.
func TestWSIngressDefaultConnectionCannotConsumeSharedPool(t *testing.T) {
	gateway := &OpenAIGatewayService{cfg: testWSIngressCfg()}
	root, done := httputil.WithRequestBodyMemoryBudget(context.Background(), gateway.RequestBodyMemoryBudget())
	defer done()
	conn, release, err := httputil.BeginWSRequestBodyMemory(root, 64<<20)
	require.NoError(t, err)
	defer release()
	require.ErrorIs(t, httputil.ReserveRequestBodyMemory(conn, 800<<20), httputil.ErrRequestBodyMemoryBudget)
	release()
	require.Zero(t, gateway.RequestBodyMemoryBudget().Snapshot().Used)
}
