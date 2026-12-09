//go:build integration && !red_old

package repository

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type draftWhitelistFixtureAdmin struct {
	service.AdminService
	accounts service.AccountRepository
}

func (a draftWhitelistFixtureAdmin) GetAccount(ctx context.Context, id int64) (*service.Account, error) {
	return a.accounts.GetByID(ctx, id)
}

type draftWhitelistFixtureTransport struct {
	service.HTTPUpstream
	host    string
	blocked *atomic.Int32
}

func (u draftWhitelistFixtureTransport) Do(req *http.Request, proxy string, id int64, concurrency int) (*http.Response, error) {
	if req.URL.Host != u.host {
		u.blocked.Add(1)
		return nil, fmt.Errorf("unexpected upstream host: %s", req.URL.Host)
	}
	return u.HTTPUpstream.Do(req, proxy, id, concurrency)
}

func (u draftWhitelistFixtureTransport) DoWithTLS(req *http.Request, proxy string, id int64, concurrency int, profile *tlsfingerprint.Profile) (*http.Response, error) {
	if req.URL.Host != u.host {
		u.blocked.Add(1)
		return nil, fmt.Errorf("unexpected upstream host: %s", req.URL.Host)
	}
	return u.HTTPUpstream.DoWithTLS(req, proxy, id, concurrency, profile)
}

func newDraftWhitelistFixtureRouter(accounts service.AccountRepository, probe *service.AccountTestService, scheduled *service.ScheduledTestService) *gin.Engine {
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("auth_method", service.AuditAuthMethodJWT) })
	accountHandler := admin.NewAccountHandler(draftWhitelistFixtureAdmin{accounts: accounts}, nil, nil, nil, nil, nil, nil, nil, probe, nil, nil, nil, nil, nil)
	router.POST("/accounts/:id/models/sync-upstream", accountHandler.SyncUpstreamModels)
	router.POST("/accounts/:id/whitelist-test-run/draft", admin.NewScheduledTestHandler(scheduled).StartDraftManualWhitelistRun)
	return router
}

func postDraftWhitelistFixture(ctx context.Context, router *gin.Engine, id int64, path string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/accounts/%d/%s", id, path), bytes.NewReader(body)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

// Real plan transactions, runner, saved-account adapter, request guard and
// shared HTTP transport. No real credential or external network is used.
func TestManualWhitelistDirectStartSendsWithinFiveSecondsAtRequestedPhysicalConcurrency(t *testing.T) {
	a, accounts := scheduledWhitelistFixture(t)
	var active, peak, arrivals atomic.Int32
	first := make(chan time.Time, 13)
	gate := make(chan struct{})
	var release sync.Once
	t.Cleanup(func() { release.Do(func() { close(gate) }) })
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		value := active.Add(1)
		for old := peak.Load(); value > old && !peak.CompareAndSwap(old, value); old = peak.Load() {
		}
		arrivals.Add(1)
		select {
		case first <- time.Now():
		default:
		}
		<-gate
		active.Add(-1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"candidates":[{"content":{"parts":[{"text":"fixture response"}]}}]}`)
	}))
	t.Cleanup(func() { release.Do(func() { close(gate) }); upstream.Close() })
	a, err := accounts.GetByID(context.Background(), a.ID)
	require.NoError(t, err)
	a.Concurrency = 3
	a.Credentials["api_key"] = "synthetic-test-key"
	a.Credentials["base_url"] = upstream.URL
	mapping := map[string]any{}
	order := []any{}
	for i := range 13 {
		model := fmt.Sprintf("gemini-fixture-%d", i)
		mapping[model] = model
		order = append(order, model)
	}
	a.Credentials["model_mapping"], a.Credentials["model_mapping_order"] = mapping, order
	require.NoError(t, accounts.Update(context.Background(), a))
	cfg := &config.Config{}
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	transport := NewHTTPUpstream(cfg)
	probe := service.NewAccountTestService(accounts, nil, nil, nil, nil, transport, cfg, nil)
	plans := &scheduledTestPlanRepository{db: integrationDB}
	scheduled := service.NewScheduledTestService(plans, NewScheduledTestResultRepository(integrationDB), accounts)
	runner := service.NewScheduledTestRunnerService(plans, scheduled, probe, nil, cfg)
	runner.Start()
	runner.RegisterManualWhitelistStarter()
	t.Cleanup(func() { release.Do(func() { close(gate) }); runner.Stop() })
	started := time.Now()
	type reply struct {
		view *service.ManualWhitelistRunView
		err  error
	}
	replies := make(chan reply, 2)
	begin := make(chan struct{})
	for range 2 {
		go func() {
			<-begin
			view, e := scheduled.StartManualWhitelistRun(context.Background(), a.ID, service.ManualWhitelistStartOptions{Concurrency: 10})
			replies <- reply{view, e}
		}()
	}
	close(begin)
	snapshots := make([]*service.ManualWhitelistRunView, 0, 2)
	initial := make([][]byte, 0, 2)
	for range 2 {
		select {
		case got := <-replies:
			require.NoError(t, got.err)
			require.NotNil(t, got.view)
			require.NotNil(t, got.view.Plan)
			require.NotNil(t, got.view.Plan.Batch)
			snapshots = append(snapshots, got.view)
			raw, e := json.Marshal(got.view)
			require.NoError(t, e)
			initial = append(initial, raw)
		case <-time.After(5 * time.Second):
			t.Fatal("parallel start did not return promptly")
		}
	}
	view := snapshots[0]
	require.Equal(t, view.Plan.Batch.RunID, snapshots[1].Plan.Batch.RunID, "both starts return the single owned round")
	require.NotNil(t, view.Plan.Batch)
	require.Len(t, view.Plan.Batch.Models, 13)
	for range 10 {
		select {
		case at := <-first:
			require.Less(t, at.Sub(started), 5*time.Second)
		case <-time.After(5 * time.Second):
			t.Fatal("direct start waited for a minute tick or production connection limit")
		}
	}
	require.EqualValues(t, 10, peak.Load(), "physical HTTP/1.1 requests must exceed the account's daily limit of 3")
	// Cancel through the real control transaction before allowing completions.
	_, err = scheduled.CancelManualWhitelistRun(context.Background(), a.ID, view.Plan.Batch.RunID)
	require.NoError(t, err)
	release.Do(func() { close(gate) })
	require.Eventually(t, func() bool {
		p, e := plans.GetManualWhitelistPlan(context.Background(), a.ID)
		return e == nil && p.BatchState == nil
	}, 5*time.Second, 20*time.Millisecond)
	require.EqualValues(t, 10, arrivals.Load(), "stop prevents the remaining three requests")
	last, err := scheduled.GetManualWhitelistRun(context.Background(), a.ID)
	require.NoError(t, err)
	require.Equal(t, service.WhitelistStopUserRequested, last.Result.Batch.StopReason)
	for i, snapshot := range snapshots {
		raw, e := json.Marshal(snapshot)
		require.NoError(t, e)
		require.Equal(t, string(initial[i]), string(raw), "a returned start response must remain immutable after execution and stop")
	}
}

func TestDraftWhitelistResumesFrozenCandidatesWithoutSavedMappings(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	a, accounts := scheduledWhitelistFixture(t)
	arrivals := make(chan string, 8)
	var directories, otherHosts atomic.Int32
	gates := map[string]chan struct{}{
		"/v1beta/models/gemini-first:generateContent":  make(chan struct{}),
		"/v1beta/models/gemini-second:generateContent": make(chan struct{}),
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/v1beta/models" {
			directories.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"models":[{"name":"models/gemini-first","supportedGenerationMethods":["generateContent"],"inputTokenLimit":4096},{"name":"models/gemini-second","supportedGenerationMethods":["generateContent"],"inputTokenLimit":4096},{"name":"models/gemini-third","supportedGenerationMethods":["generateContent"],"inputTokenLimit":4096}]}`)
			return
		}
		arrivals <- r.URL.Path
		if gate := gates[r.URL.Path]; gate != nil {
			<-gate
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"candidates":[{"content":{"parts":[{"text":"fixture response"}]},"finishReason":"STOP"}]}`)
	}))
	defer upstream.Close()
	defer func() {
		for _, gate := range gates {
			select {
			case <-gate:
			default:
				close(gate)
			}
		}
	}()
	a, err := accounts.GetByID(ctx, a.ID)
	require.NoError(t, err)
	a.Credentials = map[string]any{"api_key": "synthetic-test-key", "base_url": upstream.URL}
	require.NoError(t, accounts.Update(ctx, a))
	_, err = integrationDB.ExecContext(ctx, `UPDATE accounts SET extra=jsonb_set(COALESCE(extra,'{}'::jsonb),'{scheduled_whitelist_test}','{"scope_revision":"counted-gemini"}'::jsonb,true) WHERE id=$1`, a.ID)
	require.NoError(t, err)

	cfg := &config.Config{}
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	countedPlans, counts := whitelistRepositoryWithCounts(t)
	uncounted := &scheduledTestPlanRepository{db: integrationDB}
	results := NewScheduledTestResultRepository(integrationDB)
	scheduled := service.NewScheduledTestService(countedPlans, results, accounts)
	observer := service.NewScheduledTestService(uncounted, results, accounts)
	base, err := url.Parse(upstream.URL)
	require.NoError(t, err)
	transport := draftWhitelistFixtureTransport{HTTPUpstream: NewHTTPUpstream(cfg), host: base.Host, blocked: &otherHosts}
	probe := service.NewAccountTestService(accounts, nil, nil, nil, nil, transport, cfg, nil)
	runner := service.NewScheduledTestRunnerService(uncounted, scheduled, probe, nil, cfg)
	runner.Start()
	runner.RegisterManualWhitelistStarter()
	t.Cleanup(runner.Stop)

	router := newDraftWhitelistFixtureRouter(accounts, probe, scheduled)
	synced := postDraftWhitelistFixture(ctx, router, a.ID, "models/sync-upstream", nil)
	require.Equal(t, http.StatusOK, synced.Code, synced.Body.String())
	var catalog struct{ Data service.UpstreamModelCatalog }
	require.NoError(t, json.Unmarshal(synced.Body.Bytes(), &catalog))
	require.ElementsMatch(t, []string{"gemini-first", "gemini-second", "gemini-third"}, catalog.Data.Models)
	require.EqualValues(t, 1, directories.Load())
	otherCallsAfterSync := otherHosts.Load()
	start := func(body []byte) *service.ManualWhitelistRunView {
		t.Helper()
		rec := postDraftWhitelistFixture(ctx, router, a.ID, "whitelist-test-run/draft", body)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var view service.ManualWhitelistRunView
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &view))
		return &view
	}
	nextPath := func() string {
		t.Helper()
		select {
		case path := <-arrivals:
			return path
		case <-time.After(5 * time.Second):
			t.Fatal("the requested candidate never reached the mock upstream")
			return ""
		}
	}
	waitForResult := func(runID string) *service.ManualWhitelistRunView {
		t.Helper()
		var found *service.ManualWhitelistRunView
		require.Eventually(t, func() bool {
			var e error
			found, e = observer.GetManualWhitelistRun(ctx, a.ID)
			return e == nil && found.Result != nil && found.Result.Batch != nil && found.Result.Batch.RunID == runID
		}, 5*time.Second, 20*time.Millisecond)
		return found
	}

	emptyProtocol := ""
	startBody, err := json.Marshal(map[string]any{"concurrency": 1, "models": []service.ManualWhitelistModelInput{
		{Model: "gemini-first", PreviewProtocol: &emptyProtocol},
		{Model: "gemini-not-synced"},
		{Model: "gemini-second", PreviewProtocol: &emptyProtocol},
		{Model: "gemini-third", PreviewProtocol: &emptyProtocol},
		{Model: "gemini-third"},
	}})
	require.NoError(t, err)
	started := start(startBody)
	require.True(t, started.SupportsDraftModels)
	require.True(t, started.Plan.Batch.Draft)
	require.Len(t, started.Plan.Batch.Models, 4)
	wire, err := json.Marshal(started)
	require.NoError(t, err)
	require.NotContains(t, string(wire), "preview_protocol")
	require.Equal(t, "/v1beta/models/gemini-first:generateContent", nextPath())
	require.Equal(t, map[string]int{"SELECT": 2, "INSERT": 1, "BEGIN": 1, "COMMIT": 1}, counts.snapshot())
	runID := started.Plan.Batch.RunID
	_, err = scheduled.CancelManualWhitelistRun(ctx, a.ID, runID)
	require.NoError(t, err)
	close(gates["/v1beta/models/gemini-first:generateContent"])
	stopped := waitForResult(runID)
	require.True(t, stopped.Result.Batch.Cancelled)
	require.Equal(t, "success", stopped.Result.Batch.Models[0].Status)
	require.Eventually(t, func() bool { return counts.snapshot()["DELETE"] == 1 }, 5*time.Second, 20*time.Millisecond)

	counts.reset()
	retryBody, err := json.Marshal(map[string]any{"concurrency": 1, "retry_run_id": runID})
	require.NoError(t, err)
	retried := start(retryBody)
	require.NotEqual(t, runID, retried.Plan.Batch.RunID)
	require.Equal(t, "/v1beta/models/gemini-second:generateContent", nextPath())
	require.Equal(t, map[string]int{"SELECT": 3, "UPDATE": 1, "BEGIN": 1, "COMMIT": 1}, counts.snapshot())
	select {
	case path := <-arrivals:
		t.Fatalf("retry sent an overlapping or unexpected request: %s", path)
	case <-time.After(100 * time.Millisecond):
	}
	close(gates["/v1beta/models/gemini-second:generateContent"])
	require.Equal(t, "/v1beta/models/gemini-third:generateContent", nextPath())
	final := waitForResult(retried.Plan.Batch.RunID)
	require.True(t, final.Result.Batch.Draft)
	require.False(t, final.Applicable)
	require.Empty(t, final.RemoveModels)
	require.Equal(t, "success", final.Result.Batch.Models[0].Status)
	require.Equal(t, "skipped", final.Result.Batch.Models[1].Status)
	require.Equal(t, "success", final.Result.Batch.Models[2].Status)
	require.Equal(t, "success", final.Result.Batch.Models[3].Status)
	require.EqualValues(t, 1, directories.Load())
	require.Equal(t, otherCallsAfterSync, otherHosts.Load())
	stored, err := accounts.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.NotContains(t, stored.Credentials, "model_mapping")

	// A saved primary and the two synced candidates must use their own
	// dispatch paths in the same round. The saved row removed in the editor
	// still belongs to the account but must not reach this test fixture.
	savedMapping := map[string]any{"gemini-first": "gemini-first", "gemini-removed": "gemini-removed"}
	stored.Credentials["model_mapping"] = savedMapping
	require.NoError(t, accounts.Update(ctx, stored))
	mixed := start([]byte(`{"concurrency":1,"models":[{"model":"gemini-first"},{"model":"gemini-second","preview_protocol":""},{"model":"gemini-third","preview_protocol":""}]}`))
	require.Equal(t, "/v1beta/models/gemini-first:generateContent", nextPath())
	require.Equal(t, "/v1beta/models/gemini-second:generateContent", nextPath())
	require.Equal(t, "/v1beta/models/gemini-third:generateContent", nextPath())
	mixedResult := waitForResult(mixed.Plan.Batch.RunID)
	require.Len(t, mixedResult.Result.Batch.Models, 3)
	for _, row := range mixedResult.Result.Batch.Models {
		require.Equal(t, "success", row.Status)
	}
	require.Empty(t, arrivals)
	require.EqualValues(t, 1, directories.Load())
	stored, err = accounts.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, savedMapping, stored.Credentials["model_mapping"])
}

func TestDraftWhitelistHTTPStartReusesSyncProtocolAndOriginalSQL(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	plans, counts, id := countedManualRepository(t)
	accounts := NewAccountRepository(testEntClient(t), integrationDB, nil)
	account, err := accounts.GetByID(ctx, id)
	require.NoError(t, err)

	const model = "candidate-native-responses"
	var directories, generations, unexpected, otherHosts atomic.Int32
	modelsSent := make(chan string, 4)
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			directories.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"data":[{"id":"candidate-native-responses","supported_endpoints":["/responses"],"context_window":4096,"reasoning":false,"input_modalities":["text"]}]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/responses":
			generations.Add(1)
			var body struct{ Model string }
			if json.NewDecoder(r.Body).Decode(&body) != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			modelsSent <- body.Model
			<-release
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"ok\"}\n\ndata: {\"type\":\"response.completed\"}\n\n")
		default:
			unexpected.Add(1)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()
	defer unblock()
	base, err := url.Parse(upstream.URL)
	require.NoError(t, err)
	account.Platform = service.PlatformCommandCode
	account.Credentials = map[string]any{
		"api_key": "synthetic-test-key", "base_url": upstream.URL + "/v1",
		"api_base_urls": map[string]any{service.APIProtocolChatCompletions: upstream.URL + "/v1", service.APIProtocolResponses: upstream.URL + "/v1"},
	}
	require.NoError(t, accounts.Update(ctx, account))
	account, err = accounts.GetByID(ctx, id)
	require.NoError(t, err)
	require.NotEmpty(t, account.ScheduledWhitelistState().ScopeRevision)

	cfg := &config.Config{}
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	transport := draftWhitelistFixtureTransport{HTTPUpstream: NewHTTPUpstream(cfg), host: base.Host, blocked: &otherHosts}
	probe := service.NewAccountTestService(accounts, nil, nil, nil, nil, transport, cfg, nil)
	results := NewScheduledTestResultRepository(integrationDB)
	scheduled := service.NewScheduledTestService(plans, results, accounts)
	uncounted := &scheduledTestPlanRepository{db: integrationDB}
	runner := service.NewScheduledTestRunnerService(uncounted, scheduled, probe, nil, cfg)
	runner.Start()
	runner.RegisterManualWhitelistStarter()
	t.Cleanup(runner.Stop)

	router := newDraftWhitelistFixtureRouter(accounts, probe, scheduled)
	rec := postDraftWhitelistFixture(ctx, router, id, "models/sync-upstream", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var reply struct {
		Data struct {
			PreviewProtocols map[string]string `json:"preview_protocols"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &reply))
	require.Equal(t, service.APIProtocolResponses, reply.Data.PreviewProtocols[model])
	require.EqualValues(t, 1, directories.Load())
	otherCallsAfterSync := otherHosts.Load()

	rec = postDraftWhitelistFixture(ctx, router, id, "whitelist-test-run/draft", []byte(`{"models":[{"model":"candidate-native-responses","preview_protocol":""},{"model":"manual-unsynced"}]}`))
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), `"reason":"WHITELIST_TEST_NO_MODELS"`)
	require.Contains(t, rec.Body.String(), `"model":"candidate-native-responses"`)
	require.Contains(t, rec.Body.String(), `"reason":"draft_preview_protocol_unknown"`)
	require.Equal(t, map[string]int{"SELECT": 2, "BEGIN": 1, "ROLLBACK": 1}, counts.snapshot())
	require.Zero(t, generations.Load())

	counts.reset()
	body, err := json.Marshal(map[string]any{"concurrency": 1, "models": []map[string]string{
		{"model": model, "preview_protocol": reply.Data.PreviewProtocols[model]},
		{"model": "missing-protocol", "preview_protocol": ""},
	}})
	require.NoError(t, err)
	rec = postDraftWhitelistFixture(ctx, router, id, "whitelist-test-run/draft", body)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), `"reason_code":"draft_preview_protocol_unknown"`)
	require.NotContains(t, rec.Body.String(), "preview_protocol\"")
	select {
	case actual := <-modelsSent:
		require.Equal(t, model, actual)
	case <-ctx.Done():
		t.Fatal("no Responses request reached the fixture")
	}
	require.Equal(t, map[string]int{"SELECT": 2, "INSERT": 1, "BEGIN": 1, "COMMIT": 1}, counts.snapshot())
	counts.reset()
	unblock()
	observer := service.NewScheduledTestService(uncounted, results, accounts)
	require.Eventually(t, func() bool {
		view, e := observer.GetManualWhitelistRun(ctx, id)
		return e == nil && view.Result != nil && view.Result.Batch.Draft && view.Result.Batch.Models[0].Status == "success"
	}, 5*time.Second, 20*time.Millisecond)
	require.Eventually(t, func() bool { return counts.snapshot()["DELETE"] == 1 }, 5*time.Second, 20*time.Millisecond)
	require.Equal(t, map[string]int{"SELECT": 2, "INSERT": 1, "UPDATE": 1, "DELETE": 1, "BEGIN": 1, "COMMIT": 1}, counts.snapshot())
	require.EqualValues(t, 1, generations.Load())
	require.EqualValues(t, 1, directories.Load())
	require.Equal(t, otherCallsAfterSync, otherHosts.Load())
	require.Zero(t, unexpected.Load())
}
