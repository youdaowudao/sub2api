//go:build unit

package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func chargeCheckFixtureLog(kind, quota, requestID, taskID, model, path string) string {
	return fmt.Sprintf(`{"type":%s,"quota":%s,"request_id":%q,"model_name":%q,"other":{"task_id":%q,"request_path":%q},"created_at":1795434913}`,
		kind, quota, requestID, model, taskID, path)
}

func chargeCheckLog(rows ...string) string {
	return `{"success":true,"data":[` + strings.Join(rows, ",") + `],"has_more":false,"total":` + fmt.Sprint(len(rows)) + `}`
}

func TestVideoRelayChargeCheckEvidenceSelection(t *testing.T) {
	task := &VideoRelayTask{UpstreamRequestID: "req-a", UpstreamModel: "actual-model"}
	consume := func(quota, request, upstreamTask string) string {
		return chargeCheckFixtureLog("2", quota, request, upstreamTask, "actual-model", "/v1/videos")
	}
	matched := consume("500000", "req-a", "video-a")
	other := consume("400000", "req-b", "video-b")
	prior := &VideoRelayChargeEvidence{RequestID: "req-a", TaskID: "video-a", Quota: "500000"}
	for _, tc := range []struct {
		name          string
		body          string
		previous      *VideoRelayChargeEvidence
		taskNumber    string
		requestNumber string
		wantReason    string
		wantQuota     string
	}{
		{name: "request_only", body: chargeCheckLog(other, matched), wantQuota: "500000"},
		{name: "task_only", body: chargeCheckLog(matched), taskNumber: "video-a", requestNumber: "none", wantQuota: "500000"},
		{name: "both", body: chargeCheckLog(matched), taskNumber: "video-a", wantQuota: "500000"},
		{name: "deployment_path", body: chargeCheckLog(chargeCheckFixtureLog("2", "9", "req-a", "", "actual-model", "/tenant/v1/videos")), wantQuota: "9"},
		{name: "explicit_zero", body: chargeCheckLog(consume("0", "req-a", "video-a")), wantQuota: "0"},
		{name: "max_int64", body: chargeCheckLog(consume("9223372036854775807", "req-a", "video-a")), wantQuota: "9223372036854775807"},
		{name: "no_match", body: chargeCheckLog(other), wantReason: "no_record"},
		{name: "empty", body: chargeCheckLog(), wantReason: "no_record"},
		{name: "negative", body: chargeCheckLog(consume("-1", "req-a", "video-a")), wantReason: "invalid_quota"},
		{name: "fractional", body: chargeCheckLog(consume("0.5", "req-a", "video-a")), wantReason: "invalid_quota"},
		{name: "overflow", body: chargeCheckLog(consume("9223372036854775808", "req-a", "video-a")), wantReason: "invalid_quota"},
		{name: "missing_quota", body: chargeCheckLog(strings.Replace(matched, `"quota":500000,`, "", 1)), wantReason: "invalid_quota"},
		{name: "null_quota", body: chargeCheckLog(consume("null", "req-a", "video-a")), wantReason: "invalid_quota"},
		{name: "duplicate", body: chargeCheckLog(matched, matched), wantReason: "conflict"},
		{name: "different_task_number", body: chargeCheckLog(matched), taskNumber: "video-b", wantReason: "conflict"},
		{name: "different_request_number", body: chargeCheckLog(consume("3", "req-b", "video-a")), taskNumber: "video-a", wantReason: "conflict"},
		{name: "different_model", body: chargeCheckLog(chargeCheckFixtureLog("2", "4", "req-a", "video-a", "wrong", "/v1/videos")), wantReason: "conflict"},
		{name: "different_path", body: chargeCheckLog(chargeCheckFixtureLog("2", "4", "req-a", "video-a", "actual-model", "/v1/images")), wantReason: "conflict"},
		{name: "missing_model", body: chargeCheckLog(chargeCheckFixtureLog("2", "4", "req-a", "video-a", "", "/v1/videos")), wantReason: "incomplete"},
		{name: "non_consumption_same_request", body: chargeCheckLog(matched, chargeCheckFixtureLog("5", "0", "req-a", "", "", "")), wantReason: "conflict"},
		{name: "non_consumption_observed_task", body: chargeCheckLog(matched, chargeCheckFixtureLog("5", "0", "", "video-a", "", "")), wantReason: "conflict"},
		{name: "second_consumption_observed_task", body: chargeCheckLog(matched, consume("8", "req-b", "video-a")), wantReason: "conflict"},
		{name: "zero_non_consumption", body: chargeCheckLog(chargeCheckFixtureLog("5", "0", "req-a", "", "", "")), wantReason: "no_record"},
		{name: "prior_secondary_refund", body: chargeCheckLog(chargeCheckFixtureLog("5", "0", "", "video-a", "", "")), previous: prior, wantReason: "conflict"},
		{name: "prior_secondary_not_new_confirmation", body: chargeCheckLog(consume("8", "", "video-a")), previous: prior, wantReason: "no_record"},
		{name: "prior_incompatible_ignored", body: chargeCheckLog(other), previous: prior, taskNumber: "video-b", requestNumber: "req-b", wantQuota: "400000"},
		{name: "prior_different_secondary", body: chargeCheckLog(consume("4", "req-a", "video-b")), previous: prior, wantReason: "conflict"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observed := *task
			observed.UpstreamTaskID = tc.taskNumber
			if tc.requestNumber != "" {
				observed.UpstreamRequestID = tc.requestNumber
			}
			if tc.requestNumber == "none" {
				observed.UpstreamRequestID = ""
			}
			rows, coverage, err := parseVideoRelayChargeObservations([]byte(tc.body))
			require.NoError(t, err)
			evidence, reason := selectVideoRelayCharge(&observed, tc.previous, "/tenant/v1/videos", rows, coverage)
			require.Equal(t, tc.wantReason, reason)
			if tc.wantQuota == "" {
				require.Nil(t, evidence)
				return
			}
			require.NotNil(t, evidence)
			require.Equal(t, tc.wantQuota, evidence.Quota)
			require.Equal(t, len(rows), evidence.Coverage.Count)
			require.Equal(t, int64(1795434913), evidence.RecordTime)
		})
	}
}

func TestVideoRelayChargeCheckStrictCoverageAndIdentity(t *testing.T) {
	valid := chargeCheckFixtureLog("2", "0", "req", "video-a", "m", "/v1/videos")
	for _, tc := range []string{
		`{"success":false,"data":[]}`, `{"success":true,"data":null}`,
		`{"success":true,"data":[` + valid + `],"has_more":true}`,
		`{"success":true,"data":[],"has_more":null}`, `{"success":true,"data":[],"has_more":"false"}`,
		`{"success":true,"data":[` + valid + `],"total":0}`, `{"success":true,"data":[],"total":null}`,
		`{"success":true,"data":[],"total":-1}`, `{"success":true,"data":[],"total":1}`,
		`{"success":true,"data":[{"type":null}]}`,
		chargeCheckLog(`{"type":2,"request_id":"req","request_id":"other"}`),
		chargeCheckLog(`{"type":5,"other":{"task_id":"a","task_id":"b"}}`),
		chargeCheckLog(`{"type":5,"other":{"task_id":12}}`),
		chargeCheckLog(`{"type":2,"request_id":"` + strings.Repeat("x", 129) + `"}`),
		chargeCheckLog(`{"type":2,"request_id":"\u0000"}`),
		chargeCheckLog(`{"type":2,"other":{"task_id":"invalid/id"}}`),
		`{"success":true,"data":[` + valid + strings.Repeat(`,{"type":1}`, 999) + `]}`,
	} {
		_, _, err := parseVideoRelayChargeObservations([]byte(tc))
		require.Error(t, err)
	}
	// The original parser still accepts its historic coverage semantics and
	// ignores non-consumption records, even if they have incomplete details.
	old, err := parseVideoRelayChargeLogs([]byte(`{"success":true,"data":[` + valid + `,{"type":5,"other":{"task_id":"a","task_id":"b"}}],"total":0}`))
	require.NoError(t, err)
	require.Len(t, old, 1)
	rows, coverage, err := parseVideoRelayChargeObservations([]byte(`{"success":true,"data":[` + valid + strings.Repeat(`,{"type":1}`, 998) + `]}`))
	require.NoError(t, err)
	require.Len(t, rows, 999)
	require.Equal(t, 999, coverage.Count)
}

func TestVideoRelayChargeCheckExactSummary(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		quota, ratio, amount string
		tiny                 bool
	}{
		{"9223372036854775807", "1", "9223372036854775807", false},
		{"300000", "500000", "0.6", false},
		{"1", "3", "0.33333333", false},
		{"1", "9223372036854775807", "0", true},
		{"0", "1", "", false},
		{"25", "", "", false},
	} {
		e := &VideoRelayChargeEvidence{Quota: tc.quota, QuotaPerUnit: tc.ratio, RatioCheckedAt: &now, CheckedAt: now, RequestID: "internal-id"}
		s := e.Summary()
		require.Equal(t, tc.quota, s.Quota)
		require.Equal(t, tc.amount, s.Amount)
		require.Equal(t, tc.tiny, s.BelowDisplayPrecision)
	}
	for _, bad := range []string{`null`, `0`, `-1`, `1.5`, `9223372036854775808`, `"1"`} {
		ratio, _ := parseVideoRelayChargeRatio([]byte(`{"success":true,"data":{"quota_per_unit":` + bad + `}}`))
		require.Empty(t, ratio)
	}
	ratio, display := parseVideoRelayChargeRatio([]byte(`{"success":true,"data":{"quota_per_unit":500000,"quota_display_type":"CNY"}}`))
	require.Equal(t, "500000", ratio)
	require.Equal(t, "CNY", display)
	ratio, display = parseVideoRelayChargeRatio([]byte(`{"success":true,"data":{"quota_per_unit":1,"quota_display_type":"<bad>"}}`))
	require.Equal(t, "1", ratio)
	require.Empty(t, display)
}

type chargeCheckUnitRepo struct {
	VideoRelayRepository
	snapshot      *VideoRelayChargeSnapshot
	reads, writes int
	err           error
}

func (r *chargeCheckUnitRepo) GetAdminChargeCheck(_ context.Context, _ string) (*VideoRelayChargeSnapshot, error) {
	r.reads++
	snapshot := *r.snapshot
	return &snapshot, nil
}
func (r *chargeCheckUnitRepo) SaveAdminChargeCheck(ctx context.Context, snapshot *VideoRelayChargeSnapshot, evidence *VideoRelayChargeEvidence) (*VideoRelayChargeEvidence, bool, error) {
	r.writes++
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if r.err != nil {
		return nil, false, r.err
	}
	r.snapshot.Evidence = evidence
	return evidence, false, nil
}

type chargeCheckUnitAccounts struct {
	AccountRepository
	account *Account
	reads   int
}

func (r *chargeCheckUnitAccounts) GetVideoRelayAccount(_ context.Context, _ int64) (*Account, error) {
	r.reads++
	if r.account == nil {
		return nil, ErrAccountNotFound
	}
	return r.account, nil
}

type chargeCheckUnitSlots struct {
	ConcurrencyCache
	allow              bool
	acquired, released int
}

func (s *chargeCheckUnitSlots) AcquireAccountSlot(_ context.Context, _ int64, _ int, _ string) (bool, error) {
	s.acquired++
	return s.allow, nil
}
func (s *chargeCheckUnitSlots) ReleaseAccountSlot(_ context.Context, _ int64, _ string) error {
	s.released++
	return nil
}

type chargeCheckUnitHTTP struct {
	HTTPUpstream
	call  func(*http.Request, string, int64, int) (*http.Response, error)
	calls int
}

func (h *chargeCheckUnitHTTP) Do(req *http.Request, proxy string, id int64, limit int) (*http.Response, error) {
	h.calls++
	return h.call(req, proxy, id, limit)
}

func TestVideoRelayChargeCheckActionUsesOnlyOriginalRouteAndOneSlot(t *testing.T) {
	for _, tc := range []struct {
		name, mode, quota, reason                   string
		wantReads, wantSlots, wantCalls, wantWrites int
	}{
		{"positive", "", "500000", "", 1, 1, 2, 1},
		{"zero", "", "0", "", 1, 1, 1, 1},
		{"ratio_failed", "ratio_failed", "500000", "", 1, 1, 2, 1},
		{"ratio_previous", "ratio_previous", "500000", "", 1, 1, 2, 1},
		{"ratio_changed_quota", "ratio_changed_quota", "500001", "", 1, 1, 2, 1},
		{"ratio_changed_record", "ratio_changed_record", "500000", "", 1, 1, 2, 1},
		{"ratio_deadline", "ratio_deadline", "500000", "", 1, 1, 2, 1},
		{"canceled_during_log", "canceled", "", "read_failed", 1, 1, 1, 0},
		{"no_record", "no_record", "", "no_record", 1, 1, 1, 0},
		{"conflict_revokes", "conflict", "500000", "conflict", 1, 1, 1, 1},
		{"incomplete", "incomplete", "", "incomplete", 1, 1, 1, 0},
		{"http_failed", "http_failed", "", "read_failed", 1, 1, 1, 0},
		{"oversize", "oversize", "", "incomplete", 1, 1, 1, 0},
		{"missing_number", "missing", "", "missing_identifier", 0, 0, 0, 0},
		{"long_number", "long", "", "missing_identifier", 0, 0, 0, 0},
		{"account_removed", "removed", "", "account_unavailable", 1, 0, 0, 0},
		{"changed_site", "site", "", "route_changed", 1, 0, 0, 0},
		{"changed_key", "key", "", "route_changed", 1, 0, 0, 0},
		{"changed_headers", "headers", "", "route_changed", 1, 0, 0, 0},
		{"busy", "busy", "", "slot_busy", 1, 1, 0, 0},
		{"nonrisk", "nonrisk", "", "", 0, 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{}
			account := &Account{ID: 5, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 2, Credentials: map[string]any{
				"base_url": "https://fixture.test/tenant", "api_key": "fixture-key",
				credKeyHeaderOverrideEnabled: true, credKeyHeaderOverrides: map[string]any{"x-user": "{{user_id}}", "x-key": "{{api_key_id}}", "x-group": "{{group_id}}"},
			}}
			proxyID := int64(71)
			account.ProxyID = &proxyID
			account.Proxy = &Proxy{Host: "proxy.fixture.test", Port: 8080, Protocol: "http"}
			accounts := &chargeCheckUnitAccounts{account: account}
			slots := &chargeCheckUnitSlots{allow: tc.mode != "busy"}
			gateway := &OpenAIGatewayService{cfg: cfg, accountRepo: accounts, concurrencyService: NewConcurrencyService(slots)}
			route, err := gateway.videoRelayRoute(account)
			require.NoError(t, err)
			now := time.Now().UTC()
			task := &VideoRelayTask{TaskID: "video_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", UserID: 7, APIKeyID: 8, GroupID: 9, AccountID: account.ID,
				SiteFingerprint: route.site, CredentialFingerprint: route.credential, RouteFingerprint: route.fingerprint,
				BillingState: VideoRelayRefunded, FailureReason: VideoRelayTrackingExpired, SentAt: &now, UpstreamModel: "actual-model", UpstreamRequestID: "req-a"}
			previous := &VideoRelayChargeEvidence{CheckedAt: now.Add(-time.Hour), Quota: "500000", RequestID: "req-a", TaskID: "video-a", Model: "actual-model", PathKind: "standard", RecordTime: 1795434913, QuotaPerUnit: "1000000", RatioCheckedAt: &now}
			repo := &chargeCheckUnitRepo{snapshot: &VideoRelayChargeSnapshot{Task: task}}
			switch tc.mode {
			case "no_record", "conflict", "incomplete", "ratio_previous", "ratio_changed_quota", "ratio_changed_record", "http_failed", "oversize":
				repo.snapshot.Evidence = previous
			case "missing":
				task.UpstreamRequestID = ""
			case "long":
				task.UpstreamRequestID = strings.Repeat("a", 129)
			case "removed":
				accounts.account = nil
			case "site":
				account.Credentials["base_url"] = "https://other.fixture.test"
			case "key":
				account.Credentials["api_key"] = "other-fixture"
			case "headers":
				account.Credentials[credKeyHeaderOverrides] = map[string]any{"x-user": "changed"}
			case "nonrisk":
				task.FailureReason = VideoRelayUpstreamFailed
			}
			if tc.mode == "ratio_changed_record" {
				previous.RecordTime--
			}
			parent, cancelParent := context.WithCancel(context.Background())
			defer cancelParent()
			var totalDeadline time.Time
			httpFixture := &chargeCheckUnitHTTP{call: func(req *http.Request, proxy string, id int64, limit int) (*http.Response, error) {
				require.Equal(t, http.MethodGet, req.Method)
				require.Equal(t, "fixture.test", req.URL.Host)
				require.Equal(t, account.Proxy.URL(), proxy)
				require.Equal(t, account.ID, id)
				require.Equal(t, account.Concurrency, limit)
				require.True(t, HTTPUpstreamRedirectsDisabled(req.Context()))
				require.Equal(t, 1, slots.acquired)
				require.Zero(t, slots.released)
				deadline, ok := req.Context().Deadline()
				require.True(t, ok)
				var body string
				switch req.URL.Path {
				case "/tenant/api/log/token":
					totalDeadline = deadline
					remaining := time.Until(deadline)
					require.LessOrEqual(t, remaining, 15*time.Second)
					require.Greater(t, remaining, 14*time.Second)
					require.Equal(t, "Bearer fixture-key", getHeaderRaw(req.Header, "authorization"))
					require.Equal(t, "7", getHeaderRaw(req.Header, "x-user"))
					require.Equal(t, "8", getHeaderRaw(req.Header, "x-key"))
					require.Equal(t, "9", getHeaderRaw(req.Header, "x-group"))
					body = chargeCheckLog(chargeCheckFixtureLog("2", tc.quota, "req-a", "video-a", "actual-model", "/v1/videos"))
					switch tc.mode {
					case "no_record":
						body = chargeCheckLog()
					case "conflict":
						body = chargeCheckLog(chargeCheckFixtureLog("5", "0", "", "video-a", "", ""))
					case "incomplete":
						body = `{"success":true,"data":[],"has_more":true}`
					case "http_failed":
						return nil, errors.New("fixture transport unavailable")
					case "canceled":
						cancelParent()
						<-req.Context().Done()
						return nil, req.Context().Err()
					case "oversize":
						body = strings.Repeat(" ", 8*1024*1024+1)
					}
				case "/tenant/api/status":
					require.Equal(t, totalDeadline, deadline)
					require.Empty(t, getHeaderRaw(req.Header, "authorization"))
					require.Empty(t, getHeaderRaw(req.Header, "x-user"))
					require.Empty(t, getHeaderRaw(req.Header, "x-key"))
					require.Empty(t, getHeaderRaw(req.Header, "x-group"))
					body = `{"success":true,"data":{"quota_per_unit":500000,"quota_display_type":"USD"}}`
					if tc.mode == "ratio_deadline" {
						<-req.Context().Done()
						require.ErrorIs(t, req.Context().Err(), context.DeadlineExceeded)
						require.NoError(t, parent.Err(), "the original request is still available to save the raw charge")
						return nil, req.Context().Err()
					}
					if tc.mode == "ratio_failed" || tc.mode == "ratio_previous" || tc.mode == "ratio_changed_quota" || tc.mode == "ratio_changed_record" {
						return nil, errors.New("fixture metadata unavailable")
					}
				default:
					t.Fatalf("unexpected upstream path: %s", req.URL.Path)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			}}
			gateway.httpUpstream = httpFixture
			result, err := NewVideoRelayService(repo, gateway, nil).CheckUpstreamCharge(parent, task.TaskID)
			if tc.mode == "nonrisk" {
				require.ErrorIs(t, err, ErrVideoRelayNotFound)
			} else {
				require.NoError(t, err)
				require.Equal(t, tc.reason, result.Reason)
			}
			require.Equal(t, 1, repo.reads)
			require.Equal(t, tc.wantReads, accounts.reads)
			require.Equal(t, tc.wantSlots, slots.acquired)
			require.Equal(t, tc.wantCalls, httpFixture.calls)
			require.Equal(t, tc.wantWrites, repo.writes)
			if tc.wantCalls > 0 {
				require.Equal(t, 1, slots.released)
			} else {
				require.Zero(t, slots.released)
			}
			if tc.mode == "conflict" {
				require.Equal(t, "invalidated", result.Outcome)
				require.Nil(t, repo.snapshot.Evidence)
			}
			if tc.mode == "no_record" || tc.mode == "incomplete" || tc.mode == "http_failed" || tc.mode == "oversize" {
				require.Same(t, previous, repo.snapshot.Evidence)
			}
			if tc.mode == "ratio_failed" || tc.mode == "ratio_changed_quota" || tc.mode == "ratio_changed_record" || tc.mode == "ratio_deadline" {
				require.Equal(t, "confirmed", result.Outcome)
				require.Empty(t, result.UpstreamChargeCheck.Amount)
				require.Empty(t, result.UpstreamChargeCheck.QuotaPerUnit)
				require.Nil(t, result.UpstreamChargeCheck.RatioCheckedAt)
				require.Equal(t, tc.quota, result.UpstreamChargeCheck.Quota)
				require.Equal(t, tc.quota, repo.snapshot.Evidence.Quota)
			}
			if tc.mode == "ratio_previous" {
				require.Equal(t, "0.5", result.UpstreamChargeCheck.Amount)
				require.Equal(t, now, *result.UpstreamChargeCheck.RatioCheckedAt)
			}
			if tc.quota == "0" {
				require.False(t, result.Risk)
				require.Equal(t, "0", result.UpstreamChargeCheck.Quota)
			}
			if tc.name == "positive" {
				require.True(t, result.Risk)
				require.Equal(t, "1", result.UpstreamChargeCheck.Amount)
			}
		})
	}
}
