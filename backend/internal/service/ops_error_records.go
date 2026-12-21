package service

import (
	"context"
	"database/sql"
	"errors"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
)

// OpsErrorRecordsFilter is a read-only projection; it never changes log ingestion.
type OpsErrorRecordsFilter struct {
	OpsErrorLogFilter
	TaskID              string
	Scope               string
	Display             string
	Finance             string
	RecoveryState       string
	RecoveryWindowStart *time.Time
	RecoveryAsOf        *time.Time
}

// OpsErrorRecovery is a log-observation projection, never a persisted incident.
type OpsErrorRecovery struct {
	State            string     `json:"state"`
	LatestErrorAt    *time.Time `json:"latest_error_at,omitempty"`
	ThresholdErrorAt *time.Time `json:"threshold_error_at,omitempty"`
	RecoveredAt      *time.Time `json:"recovered_at,omitempty"`
	EverHighRisk     bool       `json:"ever_high_risk,omitempty"`
	Reason           string     `json:"reason,omitempty"`
	ScopeKey         string     `json:"scope_key,omitempty"`
}

func (f *OpsErrorRecordsFilter) HasRecoveryWindow() bool {
	return f != nil && f.RecoveryWindowStart != nil && f.RecoveryAsOf != nil && f.RecoveryWindowStart.Before(*f.RecoveryAsOf)
}

type OpsErrorRecordUser struct {
	ID    int64  `json:"id"`
	Email string `json:"email"`
}

type OpsErrorRecordKey struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Deleted bool   `json:"deleted"`
}

// A raw item embeds its original log. A grouped item exposes a sample explicitly,
// while identity counts/singletons describe all matching members, never the sample.
type OpsErrorRecord struct {
	*OpsErrorLog
	Representative      *OpsErrorLog `json:"representative,omitempty"`
	RepresentativeID    int64        `json:"representative_id,omitempty"`
	ClientStatusCode    *int         `json:"client_status_code"`
	UpstreamStatusCode  *int         `json:"upstream_status_code"`
	RecordCategory      string       `json:"record_category,omitempty"`
	RecoveryCandidateID int64        `json:"recovery_candidate_id,omitempty"`
	RecoveryCandidateAt *time.Time   `json:"recovery_candidate_at,omitempty"`
	RecoveryScopeKey    string       `json:"recovery_scope_key,omitempty"`
	// The repository returns this only for active recovery filtering. It is
	// collected into the response map (one result per candidate) below.
	Recovery            *OpsErrorRecovery   `json:"recovery,omitempty"`
	IsRequestError      bool                `json:"is_request_error"`
	IsUpstreamError     bool                `json:"is_upstream_error"`
	Count               int64               `json:"count,omitempty"`
	FirstAt             time.Time           `json:"first_at"`
	LastAt              time.Time           `json:"last_at"`
	UserCount           int64               `json:"user_count"`
	APIKeyCount         int64               `json:"api_key_count"`
	HasUnknownUser      bool                `json:"has_unknown_user"`
	HasUnknownAPIKey    bool                `json:"has_unknown_api_key"`
	SingleUser          *OpsErrorRecordUser `json:"single_user,omitempty"`
	SingleAPIKey        *OpsErrorRecordKey  `json:"single_api_key,omitempty"`
	SingleClientIP      *string             `json:"single_client_ip"`
	ClientIPCount       int64               `json:"client_ip_count"`
	HasUnknownClientIP  bool                `json:"has_unknown_client_ip"`
	SingleUserAgent     *string             `json:"single_user_agent"`
	UserAgentCount      int64               `json:"user_agent_count"`
	HasUnknownUserAgent bool                `json:"has_unknown_user_agent"`
}

type OpsErrorRecordsList struct {
	Items               []*OpsErrorRecord           `json:"items"`
	Total               int64                       `json:"total"`
	TotalRecords        int64                       `json:"total_records"`
	Page                int                         `json:"page"`
	PageSize            int                         `json:"page_size"`
	WindowStart         time.Time                   `json:"window_start"`
	WindowEnd           time.Time                   `json:"window_end"`
	Recovery            map[int64]*OpsErrorRecovery `json:"recovery,omitempty"`
	RecoveryWindowStart *time.Time                  `json:"recovery_window_start,omitempty"`
	RecoveryAsOf        *time.Time                  `json:"recovery_as_of,omitempty"`
	RecoveryError       string                      `json:"recovery_error,omitempty"`
}

func (s *OpsService) GetErrorRecords(ctx context.Context, filter *OpsErrorRecordsFilter) (*OpsErrorRecordsList, error) {
	return s.getErrorRecords(ctx, filter, 0)
}

func (s *OpsService) GetErrorRecordMembers(ctx context.Context, filter *OpsErrorRecordsFilter, id int64) (*OpsErrorRecordsList, error) {
	return s.getErrorRecords(ctx, filter, id)
}

func (s *OpsService) getErrorRecords(ctx context.Context, filter *OpsErrorRecordsFilter, id int64) (*OpsErrorRecordsList, error) {
	if err := s.RequireMonitoringEnabled(ctx); err != nil {
		return nil, err
	}
	if filter == nil || filter.StartTime == nil || filter.EndTime == nil {
		return nil, infraerrors.BadRequest("OPS_ERROR_RECORDS_INVALID_RANGE", "请选择有效的错误记录时间范围")
	}
	if s.opsRepo == nil {
		return nil, infraerrors.ServiceUnavailable("OPS_ERROR_RECORDS_LOAD_FAILED", "读取错误记录失败，本次未更新结果。请稍后重试。")
	}
	if filter.RecoveryState != "" && !filter.HasRecoveryWindow() {
		return nil, infraerrors.BadRequest("OPS_ERROR_RECORDS_INVALID_RANGE", "故障状态仅查询今天、昨天，请重新选择时间。")
	}
	if filter.RecoveryState != "" && !filter.StartTime.Before(*filter.EndTime) {
		return &OpsErrorRecordsList{
			Items: []*OpsErrorRecord{}, Page: filter.Page, PageSize: filter.PageSize,
			WindowStart: *filter.StartTime, WindowEnd: *filter.EndTime,
			RecoveryWindowStart: filter.RecoveryWindowStart, RecoveryAsOf: filter.RecoveryAsOf,
		}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var result *OpsErrorRecordsList
	var err error
	if id > 0 {
		result, err = s.opsRepo.ListErrorRecordMembers(ctx, filter, id)
	} else {
		result, err = s.opsRepo.ListErrorRecords(ctx, filter)
	}
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, infraerrors.NotFound("OPS_ERROR_NOT_FOUND", "该条记录已不存在，可能已被清理。请刷新列表。")
		}
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, infraerrors.New(504, "OPS_ERROR_RECORDS_QUERY_TIMEOUT", "错误记录查询超时，本次未更新结果。请缩小时间范围或筛选账号后重试。")
		}
		return nil, infraerrors.InternalServer("OPS_ERROR_RECORDS_LOAD_FAILED", "读取错误记录失败，本次未更新结果。请稍后重试。")
	}
	for _, item := range result.Items {
		if item.OpsErrorLog != nil {
			item.Message = sanitizeOpsErrorRecordMessage(item.Message)
			applyResponsesUploadAdviceToRecord(item, item.OpsErrorLog)
		}
		if item.Representative != nil {
			item.Representative.Message = sanitizeOpsErrorRecordMessage(item.Representative.Message)
			applyResponsesUploadAdviceToRecord(item, item.Representative)
		}
	}
	if filter.HasRecoveryWindow() {
		result.RecoveryWindowStart = filter.RecoveryWindowStart
		result.RecoveryAsOf = filter.RecoveryAsOf
		// Active filters already calculated state before pagination. Members
		// use the parent snapshot, not an additional recovery query.
		if id == 0 && filter.RecoveryState == "" {
			ids := make([]int64, 0, len(result.Items))
			seen := make(map[int64]struct{}, len(result.Items))
			for _, item := range result.Items {
				if item == nil || item.RecoveryCandidateID <= 0 {
					continue
				}
				if _, ok := seen[item.RecoveryCandidateID]; !ok {
					seen[item.RecoveryCandidateID] = struct{}{}
					ids = append(ids, item.RecoveryCandidateID)
				}
			}
			if len(ids) > 0 {
				if ctx.Err() != nil {
					result.RecoveryError = "timeout"
				} else {
					// Only this optional bulk read has a short sub-budget.
					// Do not apply the list-query error mapping to it.
					recoveryCtx, stop := context.WithTimeout(ctx, 300*time.Millisecond)
					recovery, queryErr := s.opsRepo.LoadErrorRecordRecovery(recoveryCtx, ids, *filter.RecoveryWindowStart, *filter.RecoveryAsOf)
					timedOut := errors.Is(queryErr, context.DeadlineExceeded) || errors.Is(recoveryCtx.Err(), context.DeadlineExceeded)
					stop()
					if queryErr != nil || timedOut {
						result.RecoveryError = "unavailable"
						if timedOut {
							result.RecoveryError = "timeout"
						}
					} else {
						result.Recovery = recovery
					}
				}
			}
		}
	}
	result.WindowStart = *filter.StartTime
	result.WindowEnd = *filter.EndTime
	return result, nil
}

func applyResponsesUploadAdviceToRecord(item *OpsErrorRecord, log *OpsErrorLog) {
	if item.ClientStatusCode != nil && log.StatusCode == *item.ClientStatusCode && !item.IsUpstreamError {
		applyResponsesUploadAdvice(log)
	}
}

func applyResponsesUploadAdvice(log *OpsErrorLog) {
	if !httputil.IsResponsesUploadAdvicePath(log.RequestPath) || log.AccountID != nil ||
		(log.RequestType != nil && RequestType(*log.RequestType) == RequestTypeWSV2) {
		return
	}
	clientError := log.Type == "invalid_request_error" && log.Phase == "request" && log.Owner == "client" && log.Source == "client_request"
	genericError := log.Type == "api_error" && log.Phase == "internal" && log.Owner == "platform" && log.Source == "gateway"
	if clientError || genericError {
		log.Message = httputil.ResponsesUploadFailureMessage(log.StatusCode, log.Message)
	}
}
