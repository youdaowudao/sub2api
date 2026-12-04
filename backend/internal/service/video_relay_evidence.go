package service

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/shopspring/decimal"
)

const videoRelayEvidenceFormula = "，多参计费（输出时长×分辨率单价 + 参考视频时长×单价 + 参考音频时长×单价 + 按条价）"
const videoRelayEvidencePrefix = "操作 multiGenerate, 计算参数："

type VideoRelayBillingFacts struct {
	Attempt            int                      `json:"attempt"`
	ContractHash       string                   `json:"contract_hash"`
	ObservedAt         time.Time                `json:"observed_at"`
	ReadAt             time.Time                `json:"read_at,omitempty"`
	Version            string                   `json:"upstream_version,omitempty"`
	Coverage           videoRelayChargeCoverage `json:"coverage"`
	ReferenceSeconds   *string                  `json:"reference_seconds,omitempty"`
	ReferenceQuality   string                   `json:"reference_quality"`
	NetQuota           *string                  `json:"net_quota,omitempty"`
	NetQuality         string                   `json:"net_quality"`
	RatioSubmitted     bool                     `json:"ratio_submitted,omitempty"`
	ObservedQPU        string                   `json:"observed_qpu,omitempty"`
	InitialQuota       *string                  `json:"initial_quota,omitempty"`
	InitialRecordTime  int64                    `json:"initial_record_time,omitempty"`
	AdjustmentCount    int                      `json:"adjustment_count"`
	Shape              string                   `json:"shape,omitempty"`
	BaselineCompatible bool                     `json:"baseline_compatible"`
	Reason             string                   `json:"reason,omitempty"`
	Flags              []string                 `json:"flags,omitempty"`
}

func (f *VideoRelayBillingFacts) flag(s string) {
	if !slices.Contains(f.Flags, s) {
		f.Flags = append(f.Flags, s)
	}
}
func unknownVideoRelayFacts(c *VideoRelayEvidenceContract, reason string) *VideoRelayBillingFacts {
	f := &VideoRelayBillingFacts{ReferenceQuality: "unknown", NetQuality: "unknown", BaselineCompatible: true, Reason: reason}
	if c != nil {
		f.ContractHash = c.ContractHash
	}
	return f
}
func strictNonnegativeQuota(raw json.RawMessage) (int64, bool) {
	v := strings.TrimSpace(string(raw))
	n, e := strconv.ParseInt(v, 10, 64)
	return n, e == nil && n >= 0 && strconv.FormatInt(n, 10) == v
}

var videoRelayBillingParamPattern = regexp.MustCompile(`^[a-z_][a-z0-9_]*: [0-9]+(\.[0-9]{1,2})?$`)

// The paid-branch grammar is deliberately narrow; never search arbitrary text
// for a seconds substring or trust price fields as charged amounts.
func parseVideoRelayBillingParams(content string, task *VideoRelayTask) (*string, bool) {
	if len(content) > 4096 || !strings.HasPrefix(content, videoRelayEvidencePrefix) || !strings.HasSuffix(content, videoRelayEvidenceFormula) || strings.Count(content, "计算参数：") != 1 {
		return nil, true
	}
	segment := strings.TrimSuffix(strings.TrimPrefix(content, videoRelayEvidencePrefix), videoRelayEvidenceFormula)
	if strings.Contains(segment, "，") {
		return nil, true
	}
	params := map[string]decimal.Decimal{}
	for _, pair := range strings.Split(segment, ", ") {
		if !videoRelayBillingParamPattern.MatchString(pair) {
			return nil, true
		}
		k, v, _ := strings.Cut(pair, ": ")
		if _, exists := params[k]; exists || len(v) > 32 {
			return nil, true
		}
		n, e := decimal.NewFromString(v)
		if e != nil {
			return nil, true
		}
		params[k] = n
	}
	sec, ok := params["seconds"]
	if !ok {
		return nil, true
	}
	if !sec.Equal(decimal.NewFromInt(int64(task.Seconds))) {
		return nil, false
	}
	if res, ok := params["resolution_p"]; ok {
		height, e := strconv.ParseInt(strings.TrimSuffix(task.Resolution, "p"), 10, 64)
		if e != nil || !res.Equal(decimal.NewFromInt(height)) {
			return nil, false
		}
	}
	if has, ok := params["has_ref_video"]; ok && !has.Equal(decimal.NewFromInt(1)) {
		return nil, false
	}
	if ref, ok := params["ref_video_seconds"]; ok {
		v := ref.String()
		return &v, true
	}
	return nil, true
}

type videoRelayNetRow struct {
	kind        int
	quota       int64
	at          int64
	pre, actual int64
	adjustment  bool
	valid       bool
}

func videoRelayNetRowFromFields(kind int, log map[string]json.RawMessage, details map[string]json.RawMessage) videoRelayNetRow {
	row := videoRelayNetRow{kind: kind}
	q, qOK := strictNonnegativeQuota(log["quota"])
	stamp, stampOK := strictNonnegativeQuota(log["created_at"])
	row.quota, row.at = q, stamp
	row.valid = qOK && stampOK && stamp > 0 && (kind == 2 || kind == 6)
	_, preExists := details["pre_consumed_quota"]
	_, actualExists := details["actual_quota"]
	if preExists || actualExists {
		row.adjustment = true
		pre, ok := strictNonnegativeQuota(details["pre_consumed_quota"])
		actual, ok2 := strictNonnegativeQuota(details["actual_quota"])
		row.pre, row.actual = pre, actual
		row.valid = row.valid && ok && ok2 && ((kind == 2 && actual > pre && actual-pre == q) || (kind == 6 && pre > actual && pre-actual == q))
	}
	return row
}
func videoRelayEvidenceDetails(log map[string]json.RawMessage) map[string]json.RawMessage {
	other := log["other"]
	if quoted := videoRelayString(other); quoted != "" {
		other = json.RawMessage(quoted)
	}
	obj, _ := decodeVideoRelayObject(other)
	return obj
}

// All related financial rows must form one unambiguous chain. A later
// adjustment's request id/path may differ; task id and model may not.
func videoRelayNetFinal(initial videoRelayNetRow, rows []videoRelayNetRow, success bool) (int64, string, string, bool) {
	if len(rows) == 1 && rows[0].valid && !rows[0].adjustment && rows[0].kind == 6 && rows[0].at >= initial.at && rows[0].quota == initial.quota {
		if success {
			return 0, "refund", "upstream_refunded_success", false
		}
		return 0, "refund", "", true
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].at < rows[j].at })
	current := initial.quota
	sum := big.NewInt(initial.quota)
	for start := 0; start < len(rows); {
		end := start + 1
		for end < len(rows) && rows[end].at == rows[start].at {
			end++
		}
		group := slices.Clone(rows[start:end])
		for len(group) > 0 {
			chosen := -1
			for i, r := range group {
				if !r.valid || !r.adjustment || r.at < initial.at {
					return 0, "", "invalid_adjustment", false
				}
				if r.pre == current {
					if chosen >= 0 {
						return 0, "", "ambiguous_adjustment", false
					}
					chosen = i
				}
			}
			if chosen < 0 {
				return 0, "", "incomplete_adjustment", false
			}
			r := group[chosen]
			current = r.actual
			q := big.NewInt(r.quota)
			if r.kind == 2 {
				sum.Add(sum, q)
			} else {
				sum.Sub(sum, q)
			}
			group = append(group[:chosen], group[chosen+1:]...)
		}
		start = end
	}
	if !sum.IsInt64() || sum.Int64() != current || current < 0 {
		return 0, "", "invalid_adjustment", false
	}
	if len(rows) > 0 {
		return current, "adjustments", "", true
	}
	return current, "initial", "", true
}

func parseVideoRelayBillingFacts(body []byte, version, path string, task *VideoRelayTask, c *VideoRelayEvidenceContract, success bool) (f *VideoRelayBillingFacts) {
	f = unknownVideoRelayFacts(c, "")
	defer func() {
		if c != nil && version != c.ExpectedVersion {
			f.flag("version_changed")
			f.Reason = "version_changed"
			f.ReferenceSeconds = nil
			f.ReferenceQuality = "unknown"
			if f.NetQuality == "final" {
				f.NetQuality = "observed"
			}
		}
	}()
	if validEvidenceASCII(version, 128) {
		f.Version = version
	}
	if c == nil || !c.Valid(task.UpstreamModel, task.Resolution) || !ValidVideoRelayUpstreamTaskID(task.UpstreamTaskID) ||
		task.UpstreamRequestID != "" && !validVideoRelayChargeRequestID(task.UpstreamRequestID) || !utf8.Valid(body) {
		f.Reason = "invalid_identity"
		return f
	}
	items, coverage, err := decodeVideoRelayChargeItems(body, true)
	f.Coverage = coverage
	if err != nil {
		f.Reason = "incomplete"
		return f
	}
	var initial *videoRelayNetRow
	var content string
	var rest []videoRelayNetRow
	for _, item := range items {
		log, kind, e := decodeVideoRelayChargeItem(item)
		if e != nil {
			f.Reason = "incomplete"
			return f
		}
		id, e := parseVideoRelayChargeIdentity(log, true)
		if e != nil {
			f.Reason = "invalid_identity"
			return f
		}
		if task.UpstreamRequestID != "" && id.RequestID == task.UpstreamRequestID && id.TaskID != task.UpstreamTaskID {
			f.Reason = "conflict"
			f.ReferenceQuality = "conflict"
			return f
		}
		if id.TaskID != task.UpstreamTaskID {
			continue
		}
		if id.Model != task.UpstreamModel {
			f.Reason = "conflict"
			f.ReferenceQuality = "conflict"
			return f
		}
		details := videoRelayEvidenceDetails(log)
		row := videoRelayNetRowFromFields(kind, log, details)
		if kind == 2 && !row.adjustment {
			if initial != nil || !row.valid || (id.Path != path && id.Path != videoRelayCollectionPath) ||
				task.UpstreamRequestID != "" && id.RequestID != task.UpstreamRequestID {
				f.Reason = "conflict"
				f.ReferenceQuality = "conflict"
				return f
			}
			initial = &row
			content = videoRelayString(log["content"])
		} else {
			rest = append(rest, row)
		}
	}
	if initial == nil {
		f.Reason = "no_record"
		return f
	}
	f.InitialQuota = videoTextPtr(strconv.FormatInt(initial.quota, 10))
	f.InitialRecordTime = initial.at
	f.AdjustmentCount = len(rest)
	net, shape, reason, valid := videoRelayNetFinal(*initial, rest, success)
	f.Shape = shape
	if valid || reason == "upstream_refunded_success" {
		f.NetQuota = videoTextPtr(strconv.FormatInt(net, 10))
		f.NetQuality = "observed"
	}
	if version != c.ExpectedVersion {
		f.flag("version_changed")
		f.Reason = "version_changed"
		return f
	}
	if valid {
		f.NetQuality = "final"
	} else {
		f.Reason = reason
		if reason == "upstream_refunded_success" {
			f.flag(reason)
		}
	}
	// A verified fixed net contract does not depend on a dynamic reference
	// pricing grammar, including has_ref_video=0 on a legitimate fixed task.
	if c.FixedNetOnly {
		return f
	}
	seconds, compatible := parseVideoRelayBillingParams(content, task)
	f.BaselineCompatible = compatible
	if !compatible {
		f.flag("baseline_incompatible")
	}
	if c.InitialReferenceSecondsFinal && seconds != nil && compatible {
		f.ReferenceSeconds = seconds
		f.ReferenceQuality = "verified"
		if *seconds == "0" {
			f.flag("reference_zero")
		}
	}
	return f
}

func (r *videoRelayRoute) queryVideoBillingFacts(ctx context.Context, upstream HTTPUpstream, task *VideoRelayTask, c *VideoRelayEvidenceContract, success bool) *VideoRelayBillingFacts {
	body, version, err := r.queryChargeLogWithVersion(videoRelayTrackingRequestContext(ctx, task), upstream)
	if err != nil || ctx.Err() != nil {
		reason := "read_failed"
		if errors.Is(err, errVideoRelayBodyTooLarge) {
			reason = "incomplete"
		}
		return unknownVideoRelayFacts(c, reason)
	}
	f := parseVideoRelayBillingFacts(body, version, r.collection.EscapedPath(), task, c, success)
	if ctx.Err() != nil {
		return unknownVideoRelayFacts(c, "read_failed")
	}
	return f
}

func (f *VideoRelayBillingFacts) actualCost(c *VideoRelayEvidenceContract) *big.Rat {
	if f == nil || f.NetQuality != "final" || f.NetQuota == nil || c == nil || f.Version != c.ExpectedVersion || f.ContractHash != c.ContractHash {
		return nil
	}
	q, e := strconv.ParseInt(*f.NetQuota, 10, 64)
	if e != nil || q < 0 {
		return nil
	}
	if q == 0 {
		return new(big.Rat)
	}
	if c.QuotaSource == "status" && f.ObservedQPU != c.ExpectedQPU {
		return nil
	}
	qpu, e := strconv.ParseInt(c.ExpectedQPU, 10, 64)
	if e != nil || qpu <= 0 {
		return nil
	}
	factor, e := videoRelaySnapshotDecimal(c.UnitFactor, true)
	if e != nil {
		return nil
	}
	return new(big.Rat).Mul(new(big.Rat).SetFrac64(q, qpu), factor.Rat())
}
func (f *VideoRelayBillingFacts) needRatio(c *VideoRelayEvidenceContract) bool {
	return f != nil && c != nil && c.QuotaSource == "status" && f.NetQuality == "final" && f.NetQuota != nil && *f.NetQuota != "0" && f.ObservedQPU == ""
}
func (f *VideoRelayBillingFacts) canPrice(c *VideoRelayEvidenceContract) bool {
	return f != nil && ((f.ReferenceQuality == "verified" && f.ReferenceSeconds != nil) || f.BaselineCompatible && f.actualCost(c) != nil)
}
func (f *VideoRelayBillingFacts) canDecide(c *VideoRelayEvidenceContract) bool {
	return f != nil && (f.canPrice(c) || f.Reason == "version_changed" || !f.BaselineCompatible || f.RatioSubmitted && (f.Reason == "quota_ratio_unknown" || f.Reason == "quota_ratio_changed"))
}

func (r *videoRelayRoute) queryVideoBillingRatio(ctx context.Context, upstream HTTPUpstream) (string, bool) {
	q, _, called := r.queryChargeRatioWithSubmission(ctx, upstream, true)
	return q, called
}
