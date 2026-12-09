package service

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const ManualWhitelistDefaultConcurrency = 10
const ManualWhitelistMaxConcurrency = 9007199254740991

type ManualWhitelistStartOptions struct {
	Concurrency int
	RetryRunID  string
	Draft       bool
	Models      []ManualWhitelistModelInput
}

type ManualWhitelistModelInput struct {
	Model           string  `json:"model"`
	PreviewProtocol *string `json:"preview_protocol,omitempty"`
}

const draftWhitelistScopePrefix = "draft:"
const draftWhitelistProtocolUnknown = "未发起测试。无法确定上游协议，请重新同步该模型后重试"
const draftWhitelistProtocolUnknownCode = "draft_preview_protocol_unknown"
const draftWhitelistUnsupported = "当前账号或模型不支持此文本测试"

func DraftWhitelistScopeRevision(revision string) string { return draftWhitelistScopePrefix + revision }

func (b *WhitelistBatchState) IsDraft() bool {
	return b != nil && strings.HasPrefix(b.ScopeRevision, draftWhitelistScopePrefix)
}

func whitelistPreviewTextModelAllowed(a *Account, model string) bool {
	return accountTestPreviewModelAllowed(a, model) && whitelistTextTestAccountAllowed(a, model)
}

func DraftWhitelistBatchModels(ctx context.Context, a *Account, models []ManualWhitelistModelInput) []WhitelistModelResult {
	rows := make([]WhitelistModelResult, 0, len(models))
	seen := make(map[string]bool, len(models))
	for _, input := range models {
		model := input.Model
		if seen[model] {
			continue
		}
		seen[model] = true
		row := WhitelistModelResult{Model: model, Status: "skipped"}
		switch {
		case whitelistTextModelAllowed(a, model):
			row.Status = "pending"
		case input.PreviewProtocol == nil || !whitelistPreviewTextModelAllowed(a, model):
			row.Reason = draftWhitelistUnsupported
		default:
			protocol := *input.PreviewProtocol
			row.PreviewProtocol = &protocol
			if a.routesByModel() {
				if _, known := resolveModelTestProtocol(ctx, a, model, row.PreviewProtocol); !known {
					row.Reason = draftWhitelistProtocolUnknown
					break
				}
			}
			row.Status = "pending"
		}
		rows = append(rows, row)
	}
	return rows
}

func DraftWhitelistNoModelsError(rows []WhitelistModelResult) error {
	const code = "WHITELIST_TEST_NO_MODELS"
	const message = "当前名单没有可测试的文本模型"
	var count int
	var model string
	for _, row := range rows {
		if row.Reason == draftWhitelistProtocolUnknown {
			count++
			model = row.Model
		}
	}
	if count == 0 {
		return infraerrors.BadRequest(code, message)
	}
	metadata := map[string]string{"reason": draftWhitelistProtocolUnknownCode}
	if count == 1 {
		metadata["model"] = model
		return infraerrors.BadRequest(code, fmt.Sprintf("%s。%s", model, draftWhitelistProtocolUnknown)).WithMetadata(metadata)
	}
	return infraerrors.BadRequest(code, message+"。部分模型的上游协议无法确定，请重新同步模型后重试").WithMetadata(metadata)
}

func validateManualDraftWhitelistOptions(options ManualWhitelistStartOptions) error {
	if !options.Draft {
		return nil
	}
	if (options.RetryRunID == "") == (len(options.Models) == 0) {
		return fmt.Errorf("请选择当前名单，或指定要重测的原草稿轮次")
	}
	for _, input := range options.Models {
		if input.Model == "" || strings.TrimSpace(input.Model) != input.Model ||
			(input.PreviewProtocol != nil && *input.PreviewProtocol != "" && !isNativeUpstreamProtocol(*input.PreviewProtocol)) {
			return fmt.Errorf("测试名单包含无效的模型名称或协议，请刷新名单后重试")
		}
	}
	return nil
}

// ParseAccountTestConcurrency deliberately rejects JSON exponent/fraction,
// string, null and unsafe integers rather than silently rounding them.
func ParseAccountTestConcurrency(raw json.RawMessage) (int, error) {
	if len(raw) == 0 {
		return 0, fmt.Errorf("测试并发数必须为正十进制安全整数")
	}
	for _, digit := range raw {
		if digit < '0' || digit > '9' {
			return 0, fmt.Errorf("测试并发数必须为正十进制安全整数")
		}
	}
	n, err := strconv.ParseInt(string(raw), 10, 64)
	if err != nil || n < 1 || n > ManualWhitelistMaxConcurrency || int64(int(n)) != n {
		return 0, fmt.Errorf("测试并发数必须为正十进制安全整数")
	}
	return int(n), nil
}

type manualWhitelistStarter func(context.Context, int64, ManualWhitelistStartOptions) (*ManualWhitelistRunView, error)

func (p *ScheduledTestPlan) IsConcurrentManualWhitelist() bool {
	return p != nil && p.Kind == ScheduledTestWhitelistManual && p.BatchState != nil && p.BatchState.Concurrency > 0
}

// SafeManualWhitelistView is built before mutable execution ownership is
// transferred. Neither HTTP serialization nor a browser can observe a lease.
func SafeManualWhitelistView(p *ScheduledTestPlan) *ManualWhitelistRunView {
	v := newManualWhitelistRunView()
	if p == nil {
		return v
	}
	plan := *p
	plan.BatchState = nil
	plan.CompletedResult = nil
	plan.CurrentWhitelistModels = nil
	if p.BatchState != nil {
		plan.Batch = p.BatchState.View()
	}
	if p.LastRunAt != nil {
		at := *p.LastRunAt
		plan.LastRunAt = &at
	}
	if p.NextRunAt != nil {
		at := *p.NextRunAt
		plan.NextRunAt = &at
	}
	v.Plan = &plan
	if p.CurrentWhitelistModels != nil {
		models := append([]string{}, (*p.CurrentWhitelistModels)...)
		v.TestableModels = &models
	}
	if p.CompletedResult != nil {
		result := *p.CompletedResult
		result.BatchDetails = nil
		result.Batch = p.CompletedResult.BatchDetails.View()
		v.Result = &result
		v.ApplyReason = "cancelled"
	} else if p.Enabled || p.BatchState != nil {
		v.ApplyReason = "running"
	}
	return v
}

func completedWhitelistRowValid(row WhitelistModelResult) bool {
	if row.RetryAt != nil {
		return false
	}
	switch row.Status {
	case "success":
		if (len(row.Attempts) != 1 && len(row.Attempts) != 2) || row.Attempts[len(row.Attempts)-1].Status != "success" ||
			(len(row.Attempts) == 2 && row.Attempts[0].Status != "failure") {
			return false
		}
	case "failure":
		if len(row.Attempts) != 2 || row.Attempts[0].Status != "failure" || row.Attempts[1].Status != "failure" {
			return false
		}
	default:
		return false
	}
	for _, attempt := range row.Attempts {
		if attempt.Model != row.Model || attempt.FinishedAt.IsZero() || attempt.WireProof == "" || (attempt.Status != "success" && attempt.Status != "failure") {
			return false
		}
	}
	return len(row.Attempts) != 2 || (row.Attempts[0].WireProof == row.Attempts[1].WireProof &&
		!row.Attempts[1].FinishedAt.Before(row.Attempts[0].FinishedAt.Add(2*time.Minute)))
}

// ContinueManualWhitelist preserves only completed, proven rows. Corrupt or
// stale history is rejected instead of silently creating new paid probes.
func ContinueManualWhitelist(a *Account, source, next *WhitelistBatchState) error {
	if a == nil || source == nil || next == nil || source.RunID == "" || source.ScopeRevision != next.ScopeRevision ||
		source.ConnectionProof != next.ConnectionProof || HasWhitelistInFlight(source) || source.LeaseToken != "" || source.LeaseUntil != nil ||
		len(source.Models) != len(next.Models) {
		return ErrWhitelistTestStale
	}
	uncompleted := 0
	for i := range next.Models {
		old := source.Models[i]
		row := &next.Models[i]
		if old.Model != row.Model || (old.Status == "skipped") != (row.Status == "skipped") {
			return ErrWhitelistTestStale
		}
		switch old.Status {
		case "skipped":
			if len(old.Attempts) != 0 {
				return ErrWhitelistTestStale
			}
		case "success", "failure":
			if !completedWhitelistRowValid(old) {
				return ErrWhitelistTestStale
			}
			*row = old
			row.Attempts = slices.Clone(old.Attempts)
			row.Action = ""
			row.Reason = "沿用此前同配置的测试结果"
		case "pending", "waiting_retry":
			if !source.Cancelled {
				return ErrWhitelistTestStale
			}
			fallthrough
		case "unknown":
			row.Status, row.Attempts, row.RetryAt, row.Action, row.Reason = "pending", nil, nil, "", ""
			uncompleted++
		default:
			return ErrWhitelistTestStale
		}
	}
	if uncompleted == 0 || (!next.IsDraft() && !slices.Equal(WhitelistTextTestModels(a), textRowsOfManualBatch(next))) {
		return ErrWhitelistTestStale
	}
	return nil
}

func textRowsOfManualBatch(b *WhitelistBatchState) []string {
	var models []string
	for _, row := range b.Models {
		if row.Status != "skipped" {
			models = append(models, row.Model)
		}
	}
	return models
}

func validateManualWhitelistOptions(options ManualWhitelistStartOptions) error {
	if options.Concurrency < 1 || int64(options.Concurrency) > ManualWhitelistMaxConcurrency {
		return fmt.Errorf("测试并发数必须为正十进制安全整数")
	}
	return nil
}
