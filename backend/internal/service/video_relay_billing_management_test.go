//go:build unit && !red_old

package service

import (
	"encoding/json"
	"maps"
	"math/big"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestVideoRelayBillingManagementExactCostAndStatistics(t *testing.T) {
	task := fixtureVideoRelayBillTask(t, 1, "fixed", "500000", "1")
	c, e := task.EvidenceContract()
	require.NoError(t, e)
	bill := func(q int64, params string) *VideoRelayBillingFacts {
		return parseVideoRelayBillingFacts(fixtureVideoBillBody(fixtureInitialVideoBill(fixtureBillContent(params), q)), c.ExpectedVersion, "/v1/videos", task, c, true)
	}
	f := bill(899999, "seconds: 6, ref_video_seconds: 6, has_ref_video: 1")
	out := BuildVideoBillingCostSummary(task, c, f, videoRelayStoredMoneyRat("4.98000000"), nil, "reference_seconds", true)
	require.Equal(t, "1.80000000", *out.EstimatedAtQuantity)
	require.Equal(t, "1.79999800", *out.NetCost)
	require.Equal(t, "-0.00000200", *out.CostDifference)
	require.Equal(t, "3.18000200", *out.ActualProfit)
	require.Equal(t, "final_net", out.StatsCostSource)
	require.Equal(t, 1.799998, *out.UsageStatsCost())
	require.NotContains(t, out.Flags, "cost_deviation")
	out = BuildVideoBillingCostSummary(task, c, bill(950001, "seconds: 6, ref_video_seconds: 6"), ratInt(1), nil, "reference_seconds", true)
	require.Contains(t, out.Flags, "cost_deviation")
	require.Contains(t, out.Flags, "loss")
	out = BuildVideoBillingCostSummary(task, c, bill(675000, "seconds: 6"), ratInt(4), nil, "baseline_diff", true)
	require.Nil(t, out.EstimatedAtQuantity)
	require.Nil(t, out.CostDifference)
	require.Contains(t, out.Flags, "baseline_estimated")
	f.NetQuality = "unknown"
	f.NetQuota = nil
	out = BuildVideoBillingCostSummary(task, c, f, ratInt(4), nil, "reference_seconds", true)
	require.Nil(t, out.NetCost)
	require.Equal(t, "seconds_estimate", out.StatsCostSource)
	out = BuildVideoBillingCostSummary(task, c, nil, ratInt(3), nil, "base_fallback", true)
	require.Equal(t, "maximum_estimate", out.StatsCostSource)
	require.Equal(t, "1.80000000", *out.StatsCost)
	require.True(t, videoRelayCostDeviation(new(big.Rat).SetFrac64(111, 1000), new(big.Rat).SetFrac64(1, 10)))
	require.False(t, videoRelayCostDeviation(new(big.Rat).SetFrac64(105, 100), ratInt(1)))
	free := fixtureVideoRelayBillTask(t, 0, "fixed", "500000", "1")
	freeContract, e := free.EvidenceContract()
	require.NoError(t, e)
	f = parseVideoRelayBillingFacts(fixtureVideoBillBody(fixtureInitialVideoBill(fixtureBillContent("seconds: 6, ref_video_seconds: 6"), 899999)), freeContract.ExpectedVersion, "/v1/videos", free, freeContract, true)
	out = BuildVideoBillingCostSummary(free, freeContract, f, ratInt(0), nil, "reference_seconds", true)
	require.Contains(t, out.Flags, "free_group_cost")
	require.NotContains(t, out.Flags, "loss")
	tiny := fixtureVideoRelayBillTask(t, 1, "fixed", "1000000000", "1")
	tc, e := tiny.EvidenceContract()
	require.NoError(t, e)
	f = parseVideoRelayBillingFacts(fixtureVideoBillBody(fixtureInitialVideoBill(fixtureBillContent("seconds: 6"), 1)), tc.ExpectedVersion, "/v1/videos", tiny, tc, true)
	out = BuildVideoBillingCostSummary(tiny, tc, f, ratInt(0), nil, "baseline_diff", true)
	require.Equal(t, "0.00000000", *out.NetCost)
	require.Equal(t, "+", out.Micro["net_cost"])
	require.Equal(t, "-", out.Micro["actual_profit"])
	// A real 0.9 display-unit charge rounds up but remains microscopic.
	rounded := &VideoRelayBillingCostSummary{}
	rounded.NetCost = rounded.text("net_cost", new(big.Rat).SetFrac64(9, 1000000000))
	require.Equal(t, "0.00000001", *rounded.NetCost)
	require.True(t, validVideoRelayDisplayMicro("net_cost", "+", rounded.NetCost))
	require.False(t, validVideoRelayDisplayMicro("net_cost", "-", rounded.NetCost))
	require.False(t, validVideoRelayDisplayMicro("net_cost", "+", videoTextPtr("5.00000000")))
	require.False(t, validVideoRelayDisplayMicro("net_cost", "+", nil))
	huge := fixtureVideoRelayBillTask(t, 1, "fixed", "1", "100000000")
	hc, e := huge.EvidenceContract()
	require.NoError(t, e)
	f = parseVideoRelayBillingFacts(fixtureVideoBillBody(fixtureInitialVideoBill(fixtureBillContent("seconds: 6"), 999999)), hc.ExpectedVersion, "/v1/videos", huge, hc, true)
	out = BuildVideoBillingCostSummary(huge, hc, f, ratInt(4), nil, "baseline_diff", true)
	require.Contains(t, out.Flags, "stats_cost_unrepresentable")
	require.Equal(t, "maximum_estimate", out.StatsCostSource)
	require.Equal(t, "99999900000000.00000000", *out.NetCost)
}

func TestVideoRelayBillingReviewIndependentFacts(t *testing.T) {
	task := fixtureVideoRelayBillTask(t, 1, "status", "500000", "1")
	c, e := task.EvidenceContract()
	require.NoError(t, e)
	task.BillingState = VideoRelayCharged
	task.Status = VideoRelayStatusCompleted
	task.ChargedAmountText = videoTextPtr("3.78000000")
	bill := func(q int64, secs string, ratio bool) *VideoRelayBillingFacts {
		f := parseVideoRelayBillingFacts(fixtureVideoBillBody(fixtureInitialVideoBill(fixtureBillContent("seconds: 6, ref_video_seconds: "+secs), q)), c.ExpectedVersion, "/v1/videos", task, c, true)
		if ratio {
			f.RatioSubmitted = true
			f.ObservedQPU = "500000"
		}
		return f
	}
	s := &VideoRelayNetCheckSnapshot{Task: task}
	now := time.Unix(500, 0)
	prior := NextVideoRelayBillingReview(s, c, bill(600000, "2", true), "", now)
	require.NotNil(t, prior.LastSuccess)
	require.NotNil(t, prior.LastVerifiedReference)
	require.Equal(t, prior.LastSuccess.CheckedAt, prior.LastVerifiedReference.CheckedAt)
	s.Prior = prior
	next := NextVideoRelayBillingReview(s, c, bill(650000, "3", false), "quota_ratio_unknown", now.Add(time.Second))
	require.Equal(t, prior.LastSuccess, next.LastSuccess)
	require.Equal(t, "3", next.LastVerifiedReference.ReferenceSeconds)
	require.Contains(t, next.LastAttempt.Costs.Flags, "changed_since_check")
	s.Prior = next
	unknown := NextVideoRelayBillingReview(s, c, nil, "no_record", now.Add(2*time.Second))
	require.Equal(t, next.LastVerifiedReference, unknown.LastVerifiedReference)
	require.Equal(t, next.LastSuccess, unknown.LastSuccess)
	require.Equal(t, "unverified", unknown.ReviewState)
	over := NextVideoRelayBillingReview(&VideoRelayNetCheckSnapshot{Task: task}, c, bill(650000, "7", true), "", now.Add(2*time.Second))
	require.Contains(t, over.LastAttempt.Costs.Flags, "over_budget")
	require.Equal(t, "7", over.LastVerifiedReference.ReferenceSeconds)
	s.Prior = unknown
	another := NextVideoRelayBillingReview(s, c, bill(700000, "4", false), "quota_ratio_unknown", now.Add(3*time.Second))
	require.Contains(t, another.LastAttempt.Costs.Flags, "changed_since_check")
	check := BuildVideoRelayBillingCheck(task, another, "alert", []byte(`["changed_since_check"]`), true, true)
	missingClassification := BuildVideoRelayBillingCheck(task, another, "", nil, true, true)
	require.Equal(t, "alert", missingClassification.State)
	require.Contains(t, missingClassification.Flags, "evidence_unreadable")
	raw, e := json.Marshal(check)
	require.NoError(t, e)
	for _, private := range []string{"contract_hash", "unit_factor", "expected_qpu", "upstream_version", "observed_qpu", "admission_profile"} {
		require.NotContains(t, string(raw), private)
	}
}

func TestVideoRelayEvidenceFixedAdmissionAndIndependentLists(t *testing.T) {
	a := fixtureVideoRelayReferenceAccount(41, map[string]any{"reference_limits": map[string]any{"max_videos": 1, "max_total": 1, "reference_resolutions": []string{"720p"}}, "reference_upstream_limits": map[string]any{"video_total_le_output": true}})
	p := fixtureVideoRelayEvidenceProfile(nil)
	p.FixedNetModels = map[string][]string{"base-video": {"720p"}}
	raw := profileMap(p)
	raw["confirm_verified"] = true
	a.Credentials[VideoRelayEvidenceProfileKey] = raw
	require.NoError(t, applyVideoRelayEvidenceUpdate(&a, nil, map[string]any{VideoRelayEvidenceProfileKey: raw}, true, time.Now()))
	_, ok := verifiedVideoRelayEvidenceProfile(&a)
	require.True(t, ok)
	require.Nil(t, VideoRelayEvidenceProjection(&a))
	_, _, ok = a.videoRelayEvidenceReady("base-video", "720p", true)
	require.False(t, ok)
	task := &VideoRelayTask{UpstreamModel: "base-video", Resolution: "720p"}
	admission := VideoRelayFixedAdmission(&a, task)
	require.NotNil(t, admission)
	require.True(t, admission.FixedNetOnly)
	require.True(t, admission.Valid(task.UpstreamModel, task.Resolution))
	p.Models = map[string][]string{"base-video": {"720p"}}
	old := maps.Clone(a.Credentials)
	raw = profileMap(p)
	raw["confirm_verified"] = true
	a.Credentials[VideoRelayEvidenceProfileKey] = raw
	require.NoError(t, applyVideoRelayEvidenceUpdate(&a, old, map[string]any{VideoRelayEvidenceProfileKey: raw}, true, time.Now()))
	c, _, ok := a.videoRelayEvidenceReady("base-video", "720p", true)
	require.True(t, ok)
	require.False(t, c.FixedNetOnly)
	p.FixedNetModels = nil
	old = maps.Clone(a.Credentials)
	raw = profileMap(p)
	a.Credentials[VideoRelayEvidenceProfileKey] = raw
	require.NoError(t, applyVideoRelayEvidenceUpdate(&a, old, map[string]any{VideoRelayEvidenceProfileKey: raw}, true, time.Now()))
	_, _, ok = a.videoRelayEvidenceReady("base-video", "720p", true)
	require.False(t, ok)
	raw["confirm_verified"] = true
	a.Credentials[VideoRelayEvidenceProfileKey] = raw
	require.NoError(t, applyVideoRelayEvidenceUpdate(&a, old, map[string]any{VideoRelayEvidenceProfileKey: raw}, true, time.Now()))
	n, _, ok := a.videoRelayEvidenceReady("base-video", "720p", true)
	require.True(t, ok)
	require.Equal(t, c.ContractHash, n.ContractHash)
	require.Nil(t, VideoRelayFixedAdmission(&a, task))
}

// Historical 18-interface matrix, representative legal fixtures only. No
// assumption is made about today's production prices or upstream limits.
