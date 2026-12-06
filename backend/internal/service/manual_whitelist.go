package service

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"time"
)

const ManualWhitelistDefaultConcurrency = 10
const ManualWhitelistMaxConcurrency = 9007199254740991

type ManualWhitelistStartOptions struct {
	Concurrency int
	RetryRunID  string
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
	if uncompleted == 0 || !slices.Equal(WhitelistTextTestModels(a), textRowsOfManualBatch(next)) {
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
