//go:build unit && !red_old

package service

import (
	"encoding/json"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func fixtureVideoRelayBillTask(t *testing.T, m float64, quotaSource, qpu, unit string) *VideoRelayTask {
	t.Helper()
	sale, cost := dynamicRule("720p", VideoRelayPricePerSecond, .53, .30), dynamicRule("720p", VideoRelayPricePerSecond, .15, .15)
	yes := true
	quote, err := quoteVideoRelayDynamic(&sale, &cost, &videoRelayReferenceUpstreamLimits{VideoTotalLEOutput: &yes}, 6, 1, m)
	require.NoError(t, err)
	p := fixtureVideoRelayEvidenceProfile(map[string][]string{"provider-video": {"720p"}})
	p.QuotaSource, p.ExpectedQPU, p.UnitFactor = quotaSource, qpu, unit
	c := p.Contract("provider-video", "720p")
	quote.Snapshot.EvidenceProfile = &c
	raw, err := videoRelayDynamicSnapshotJSON(quote)
	require.NoError(t, err)
	now := time.Unix(100, 0)
	return &VideoRelayTask{TaskID: "video_fixture", UpstreamModel: "provider-video", Resolution: "720p", Seconds: 6, TotalCost: quote.Cost.TotalCost, HoldAmount: quote.Cost.ActualCost,
		UpstreamCost: &quote.UpstreamCost, TotalCostText: VideoRelayMoneyText(quote.Cost.TotalCost), HoldAmountText: VideoRelayMoneyText(quote.Cost.ActualCost), RateMultiplier: m,
		UpstreamTaskID: "upstream-fixture", UpstreamRequestID: "request-fixture", BillingState: VideoRelayHeld, BillingSnapshotRaw: raw, BillingCompletionObservedAt: &now}
}
func fixtureInitialVideoBill(content string, quota int64) map[string]any {
	return map[string]any{"type": 2, "quota": quota, "created_at": 10, "model_name": "provider-video", "request_id": "request-fixture", "content": content,
		"other": map[string]any{"task_id": "upstream-fixture", "request_path": "/v1/videos", "video_pricing": map[string]any{"output_per_second": 0.19}}}
}
func fixtureNetAdjust(kind int, quota, pre, actual int64, at int) map[string]any {
	return map[string]any{"type": kind, "quota": quota, "created_at": at, "model_name": "provider-video", "request_id": "different-adjustment",
		"other": map[string]any{"task_id": "upstream-fixture", "pre_consumed_quota": pre, "actual_quota": actual}}
}
func fixtureVideoBillBody(rows ...map[string]any) []byte {
	b, _ := json.Marshal(map[string]any{"success": true, "data": rows})
	return b
}
func fixtureBillContent(parameters string) string {
	return videoRelayEvidencePrefix + parameters + videoRelayEvidenceFormula
}

func TestVideoRelayEvidenceNetAndReferenceIndependence(t *testing.T) {
	task := fixtureVideoRelayBillTask(t, 1, "fixed", "500000", "1")
	c, err := task.EvidenceContract()
	require.NoError(t, err)
	parse := func(version string, success bool, rows ...map[string]any) *VideoRelayBillingFacts {
		return parseVideoRelayBillingFacts(fixtureVideoBillBody(rows...), version, "/v1/videos", task, c, success)
	}
	initial := fixtureInitialVideoBill(fixtureBillContent("has_ref_video: 1.00, ref_video_seconds: 6.00, seconds: 6.00"), 899999)
	f := parse(c.ExpectedVersion, true, initial)
	require.Equal(t, "verified", f.ReferenceQuality)
	require.Equal(t, "6", *f.ReferenceSeconds)
	require.Equal(t, "899999", *f.NetQuota)
	require.Equal(t, "final", f.NetQuality)
	require.Equal(t, "initial", f.Shape)
	// Net arithmetic does not depend on the configured or displayed quote.
	require.Equal(t, "1.79999800", roundVideoRelayRat(f.actualCost(c)).StringFixed(8))
	_, normal := calculateVideoRelayReconciliation(task, f, nil, "")
	require.NotContains(t, normal.Flags, "cost_deviation")
	initial["quota"] = 449999
	f = parse(c.ExpectedVersion, true, initial)
	require.Equal(t, "6", *f.ReferenceSeconds)
	require.Equal(t, "449999", *f.NetQuota)
	amount, mismatch := calculateVideoRelayReconciliation(task, f, nil, "")
	require.Contains(t, mismatch.Flags, "cost_deviation")
	require.Equal(t, 4.98, amount.ActualCost)
	initial["quota"] = 899999
	// Same-second adjustments arrive in reverse order and are chained by exact pre/actual.
	a := fixtureNetAdjust(2, 100001, 899999, 1000000, 11)
	b := fixtureNetAdjust(6, 200000, 1000000, 800000, 11)
	f = parse(c.ExpectedVersion, true, b, initial, a)
	require.Equal(t, "800000", *f.NetQuota)
	require.Equal(t, "final", f.NetQuality)
	require.Equal(t, 2, f.AdjustmentCount)
	f = parse(c.ExpectedVersion, true, initial, b)
	require.Nil(t, f.NetQuota)
	require.Equal(t, "verified", f.ReferenceQuality)
	f = parse(c.ExpectedVersion, true, initial, a, a)
	require.Equal(t, "unknown", f.NetQuality)
	require.Equal(t, "verified", f.ReferenceQuality)
	refund := map[string]any{"type": 6, "quota": 899999, "created_at": 11, "model_name": "provider-video", "other": map[string]any{"task_id": "upstream-fixture"}}
	f = parse(c.ExpectedVersion, false, initial, refund)
	require.Equal(t, "0", *f.NetQuota)
	require.Equal(t, "final", f.NetQuality)
	f = parse(c.ExpectedVersion, true, initial, refund)
	require.Equal(t, "observed", f.NetQuality)
	require.Nil(t, f.actualCost(c))
	require.Contains(t, f.Flags, "upstream_refunded_success")
	f = parse("version-changed", true, initial)
	require.Equal(t, "observed", f.NetQuality)
	require.Nil(t, f.ReferenceSeconds)
	require.Nil(t, f.actualCost(c))
	require.Contains(t, f.Flags, "version_changed")
	initial["request_id"] = "wrong"
	f = parse(c.ExpectedVersion, true, initial)
	require.Equal(t, "conflict", f.Reason)
	require.Nil(t, f.NetQuota)
}
func TestVideoRelayEvidenceStrictGrammarWindowAndFinality(t *testing.T) {
	task := fixtureVideoRelayBillTask(t, 1, "status", "500000", "1")
	c, err := task.EvidenceContract()
	require.NoError(t, err)
	for _, tc := range []struct {
		params            string
		valid, compatible bool
	}{
		{"seconds: 6, ref_video_seconds: 0.00", true, true},
		{"ref_video_seconds: 6.00, seconds: 6.0, resolution_p: 720", true, true},
		{"seconds: 5, ref_video_seconds: 6", false, false},
		{"seconds: 6, resolution_p: 480, ref_video_seconds: 6", false, false},
		{"seconds: 6, has_ref_video: 0, ref_video_seconds: 6", false, false},
		{"seconds: 6, ref_video_seconds: 1e2", false, true},
		{"seconds: 6, ref_video_seconds: 6, ref_video_seconds: 4", false, true},
		{"seconds: 6, ref_video_seconds: -1", false, true},
		{"seconds: 6, ref_video_seconds: 999999999999999999999999999999999", false, true},
		{"seconds: 6, ref_video_seconds: 6, prompt: text", false, true},
		{"seconds: 6, has_ref_video: 1", false, true},
	} {
		f := parseVideoRelayBillingFacts(fixtureVideoBillBody(fixtureInitialVideoBill(fixtureBillContent(tc.params), 899999)), c.ExpectedVersion, "/v1/videos", task, c, true)
		require.Equal(t, tc.valid, f.ReferenceSeconds != nil, tc.params)
		require.Equal(t, tc.compatible, f.BaselineCompatible, tc.params)
		require.Equal(t, "final", f.NetQuality)
	}
	initial := fixtureInitialVideoBill("prompt injection "+fixtureBillContent("seconds: 6, ref_video_seconds: 99"), 899999)
	initial["other"].(map[string]any)["ref_video_seconds"] = 99
	f := parseVideoRelayBillingFacts(fixtureVideoBillBody(initial), c.ExpectedVersion, "/v1/videos", task, c, true)
	require.Nil(t, f.ReferenceSeconds)
	require.Nil(t, f.actualCost(c))
	require.Equal(t, "final", f.NetQuality)
	f.RatioSubmitted = true
	f.ObservedQPU = "500001"
	require.Nil(t, f.actualCost(c))
	f.ObservedQPU = "500000"
	require.NotNil(t, f.actualCost(c))
	initial["content"] = fixtureBillContent("seconds: 6, ref_video_seconds: 6")
	c2 := *c
	c2.InitialReferenceSecondsFinal = false
	p := fixtureVideoRelayEvidenceProfile(map[string][]string{"provider-video": {"720p"}})
	p.InitialReferenceSecondsFinal = false
	p.QuotaSource = "status"
	c2 = p.Contract("provider-video", "720p")
	f = parseVideoRelayBillingFacts(fixtureVideoBillBody(initial), c2.ExpectedVersion, "/v1/videos", task, &c2, true)
	require.Nil(t, f.ReferenceSeconds)
	require.Equal(t, "final", f.NetQuality)
	c2.Finality = "not_verified"
	f = parseVideoRelayBillingFacts(fixtureVideoBillBody(initial), c2.ExpectedVersion, "/v1/videos", task, &c2, true)
	require.Equal(t, "unknown", f.NetQuality)
	full := make([]map[string]any, 1000)
	for i := range full {
		full[i] = initial
	}
	f = parseVideoRelayBillingFacts(fixtureVideoBillBody(full...), c.ExpectedVersion, "/v1/videos", task, c, true)
	require.Equal(t, "incomplete", f.Reason)
	require.Nil(t, f.NetQuota)
	body := fixtureVideoBillBody(initial)
	body = []byte(strings.TrimSuffix(string(body), "}") + `,"has_more":true}`)
	f = parseVideoRelayBillingFacts(body, c.ExpectedVersion, "/v1/videos", task, c, true)
	require.Equal(t, "incomplete", f.Reason)
}
func TestVideoRelayReconciliationExactFormula(t *testing.T) {
	for _, m := range []float64{0, 1, 1.5} {
		task := fixtureVideoRelayBillTask(t, m, "fixed", "500000", "1")
		c, e := task.EvidenceContract()
		require.NoError(t, e)
		for _, tc := range []struct {
			params           string
			quota            int64
			expectedG, basis string
		}{
			{"seconds: 6, ref_video_seconds: 6", 899999, "4.98000000", "reference_seconds"},
			{"seconds: 6, ref_video_seconds: 3", 449999, "4.08000000", "reference_seconds"},
			{"seconds: 6", 675000, "4.08000000", "baseline_diff"},
			{"seconds: 6", 449999, "3.18000000", "baseline_diff"},
			{"seconds: 6", 0, "3.18000000", "baseline_diff"},
			{"seconds: 6, ref_video_seconds: 99", 999999, "4.98000000", "reference_seconds"},
			{"seconds: 5", 675000, "3.18000000", "base_fallback"},
		} {
			f := parseVideoRelayBillingFacts(fixtureVideoBillBody(fixtureInitialVideoBill(fixtureBillContent(tc.params), tc.quota)), c.ExpectedVersion, "/v1/videos", task, c, true)
			amounts, summary := calculateVideoRelayReconciliation(task, f, nil, f.Reason)
			require.Equal(t, tc.expectedG, VideoRelayMoneyText(amounts.TotalCost))
			require.Equal(t, tc.basis, summary.Basis)
			g, _ := new(big.Rat).SetString(tc.expectedG)
			expect := roundVideoRelayRat(ratMul(g, new(big.Rat).SetFloat64(m))).StringFixed(8)
			require.Equal(t, expect, VideoRelayMoneyText(amounts.ActualCost))
			require.LessOrEqual(t, amounts.ActualCost, task.HoldAmount)
			require.LessOrEqual(t, amounts.TotalCost, task.TotalCost)
			if tc.basis != "reference_seconds" {
				require.Nil(t, summary.ReferenceSeconds)
			}
		}
		amount, summary := calculateVideoRelayReconciliation(task, nil, new(big.Rat).SetFrac64(45, 100), "fixture")
		require.Equal(t, "4.08000000", VideoRelayMoneyText(amount.TotalCost))
		require.Equal(t, "reference_fee", summary.Basis)
	}
	tiny := fixtureVideoRelayBillTask(t, 0.000001, "fixed", "500000", "1")
	tiny.RateMultiplier = 0 // legacy NUMERIC rate_multiplier rounded when read
	tinyAmount, _ := calculateVideoRelayReconciliation(tiny, nil, nil, "missing_evidence")
	require.Equal(t, "0.00000318", VideoRelayMoneyText(tinyAmount.ActualCost))

	task := fixtureVideoRelayBillTask(t, 1.5, "fixed", "3", "1")
	c, err := task.EvidenceContract()
	require.NoError(t, err)
	f := parseVideoRelayBillingFacts(fixtureVideoBillBody(fixtureInitialVideoBill(fixtureBillContent("seconds: 6"), 4)), c.ExpectedVersion, "/v1/videos", task, c, true)
	// Exact C=4/3; 3.18 + (4/3-.9)*2 = 4.04666666..., *1.5 = 6.07.
	a, s := calculateVideoRelayReconciliation(task, f, nil, "")
	require.Equal(t, "4.04666667", VideoRelayMoneyText(a.TotalCost))
	require.Equal(t, "6.07000000", VideoRelayMoneyText(a.ActualCost))
	require.Equal(t, "baseline_diff", s.Basis)
	task.BillingSnapshotRaw = []byte(`{"version":1,"mode":"reference_seconds","base_sale":"3.18","rate_multiplier":"1.5"}`)
	a, s = calculateVideoRelayReconciliation(task, nil, nil, "configuration_invalid")
	require.Equal(t, 4.77, a.ActualCost)
	task.BillingSnapshotRaw = []byte(`{"version":1,"mode":"reference_seconds","base_sale":"bad","rate_multiplier":"1.5"}`)
	a, s = calculateVideoRelayReconciliation(task, nil, nil, "configuration_invalid")
	require.Zero(t, a.ActualCost)
	require.Contains(t, s.Flags, "configuration_invalid_critical")
	// Corrupt legacy-sized holds cannot force a charge or permanently
	// block delivery of a successfully generated video.
	task.HoldAmountText = "123456789.12345678"
	task.TotalCostText = task.HoldAmountText
	_, e := ResolveVideoRelaySettlementAmounts(task, &a)
	require.NoError(t, e)
	_, e = ResolveVideoRelaySettlementAmounts(task, &VideoRelaySettlementAmounts{TotalCost: 1, ActualCost: 1})
	require.Error(t, e)
}
func TestVideoRelayReconciliationBudgetAndEvidenceOwnership(t *testing.T) {
	task := fixtureVideoRelayBillTask(t, 1, "status", "500000", "1")
	c, e := task.EvidenceContract()
	require.NoError(t, e)
	now := *task.BillingCompletionObservedAt
	lease := now.Add(2 * time.Minute)
	task.TrackingLease = &lease
	raw, e := NewVideoRelayReconciliation(false, false)
	require.NoError(t, e)
	task.BillingReconciliationRaw = raw
	for i := 1; i <= 3; i++ {
		raw, e = NextVideoRelayReconcileAttempt(task, true)
		require.NoError(t, e)
		task.BillingReconciliationRaw = raw
		state, e := task.ReadReconciliation()
		require.NoError(t, e)
		require.Equal(t, i, state.LogAttempts)
		require.Equal(t, i, *state.RatioOwnerAttempt)
		f := unknownVideoRelayFacts(c, "read_failed")
		f.Attempt = i
		f.ObservedAt = now.Add(time.Duration(i) * time.Second)
		raw, e = MergeVideoRelayReconcileFinish(task, &VideoRelayReconcileFinish{Facts: f, Attempt: i, ReleaseRatio: i < 3, Reason: f.Reason})
		require.NoError(t, e)
		task.BillingReconciliationRaw = raw
	}
	_, e = NextVideoRelayReconcileAttempt(task, true)
	require.Error(t, e)
	state, e := task.ReadReconciliation()
	require.NoError(t, e)
	require.Equal(t, 3, *state.RatioOwnerAttempt)
	require.True(t, task.ReconcileBudgetExhausted(now))
	f := parseVideoRelayBillingFacts(fixtureVideoBillBody(fixtureInitialVideoBill(fixtureBillContent("seconds: 6, ref_video_seconds: 3"), 675000)), c.ExpectedVersion, "/v1/videos", task, c, true)
	f.Attempt = 3
	f.ObservedAt = now.Add(time.Second * 3)
	task.BillingGrantedAt = f.ObservedAt
	decision := &VideoRelayReconcileDecision{Facts: f, Attempt: 3}
	amount, raw, e := ValidateVideoRelayReconcileSettlement(task, task, decision, now.Add(time.Second*4))
	require.NoError(t, e)
	require.Equal(t, 4.08, amount.ActualCost)
	require.Contains(t, string(raw), "reference_seconds")
	decision.Attempt = 2
	_, _, e = ValidateVideoRelayReconcileSettlement(task, task, decision, now.Add(time.Second*4))
	require.Error(t, e)
	decision.Attempt = 3
	f.ObservedAt = now.Add(VideoRelayBillingWindow)
	_, _, e = ValidateVideoRelayReconcileSettlement(task, task, decision, now.Add(time.Second*4))
	require.Error(t, e)
	require.True(t, task.BillingPending())
	require.Equal(t, "reconciling", VideoRelayCustomerBilling(task).State)
	task.BillingReconciliationRaw = []byte(`{"version":1,"log_attempts":99}`)
	_, e = NextVideoRelayReconcileAttempt(task, true)
	require.Error(t, e)
	a, _, e := ValidateVideoRelayReconcileSettlement(task, task, &VideoRelayReconcileDecision{Reason: "configuration_invalid"}, now)
	require.NoError(t, e)
	require.Equal(t, 3.18, a.ActualCost)
	for _, raw := range []string{`{"version":1}`, `{"version":1,"log_attempts":null}`} {
		task.BillingReconciliationRaw = []byte(raw)
		_, e = NextVideoRelayReconcileAttempt(task, true)
		require.Error(t, e)
	}
	f.ObservedAt = now.Add(3 * time.Second)
	f.ObservedQPU, f.RatioSubmitted = "500000", true
	r := VideoRelayReconciliation{Version: 1, LogAttempts: 3, Facts: f}
	task.BillingReconciliationRaw, e = json.Marshal(r)
	require.NoError(t, e)
	_, e = task.ReadReconciliation()
	require.Error(t, e)
	a, _, e = ValidateVideoRelayReconcileSettlement(task, task, &VideoRelayReconcileDecision{Reason: "configuration_invalid"}, now)
	require.NoError(t, e)
	require.Equal(t, 3.18, a.ActualCost)
	owner := 3
	r.RatioOwnerAttempt = &owner
	for _, mutate := range []func(*VideoRelayBillingFacts){
		func(f *VideoRelayBillingFacts) { v := true; f.Coverage.HasMore = &v },
		func(f *VideoRelayBillingFacts) { v := f.Coverage.Count + 1; f.Coverage.Total = &v },
		func(f *VideoRelayBillingFacts) { f.InitialQuota = videoTextPtr("bad") },
		func(f *VideoRelayBillingFacts) { f.InitialQuota = videoTextPtr("1") },
		func(f *VideoRelayBillingFacts) {
			f.Shape = "refund"
			f.NetQuota = videoTextPtr("0")
			f.AdjustmentCount = 1
			f.Coverage.Count = 2
		},
		func(f *VideoRelayBillingFacts) {
			f.NetQuality = "unknown"
			f.NetQuota = nil
			f.AdjustmentCount = f.Coverage.Count
		},
	} {
		bad := *f
		mutate(&bad)
		r.Facts = &bad
		task.BillingReconciliationRaw, e = json.Marshal(r)
		require.NoError(t, e)
		_, e = task.ReadReconciliation()
		require.Error(t, e)
	}
}
