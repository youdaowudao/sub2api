package service

import (
	"context"
	"net/http"
	"time"
)

type VideoRelayOpsObservation struct {
	HTTPStatus int
	RequestID  string
	At         time.Time
	Message    string
}

func videoRelayOpsObservation(o *videoRelayResponseObservation) *VideoRelayOpsObservation {
	if o == nil || o.response == nil {
		return nil
	}
	return &VideoRelayOpsObservation{HTTPStatus: o.response.StatusCode, RequestID: videoRelayRequestID(o.response), At: o.at, Message: SafeAsyncTaskReason(ExtractUpstreamErrorMessage(o.body))}
}

func (s *VideoRelayService) reportVideoFailure(ctx context.Context, previous, task *VideoRelayTask, change VideoRelaySettlement, rank int, fact string) {
	if task == nil || !s.ops.Enabled(ctx) {
		return
	}
	meta := NewOpsAsyncTask("video_relay", task.TaskID, fact)
	meta.Stage, meta.ResultState, meta.ReasonCode = fact, "failed", task.FailureReason
	meta.EvidenceRank = rank
	meta.UpstreamTaskID, meta.UpstreamRequestID = task.UpstreamTaskID, task.UpstreamRequestID
	phase, status := "internal", http.StatusInternalServerError
	dispatch := "unknown"
	attempted := previous != nil && previous.Status == VideoRelayStatusUnconfirmed
	if task.UpstreamRequestID != "" || ValidVideoRelayUpstreamTaskID(task.UpstreamTaskID) {
		dispatch = "sent"
		attempted = true
	}
	if task.FailureReason == VideoRelayNotSent {
		dispatch = "not_sent"
		attempted = false
		status = http.StatusServiceUnavailable
		meta.UpstreamTaskID = ""
		meta.UpstreamRequestID = ""
	}
	switch task.FailureReason {
	case VideoRelayUpstreamRejected, VideoRelayUpstreamFailed:
		phase, status, dispatch, attempted = "upstream", http.StatusBadGateway, "sent", true
	case VideoRelayUnconfirmed, VideoRelayTrackingExpired:
		meta.ResultState = "unknown"
		status = http.StatusGatewayTimeout
	}
	observation := change.OpsObservation
	for _, raw := range []string{task.OpsDiagnostic, change.UpstreamDiagnostic} {
		if d := DecodeVideoRelayUpstreamDiagnostic(raw); d != nil {
			at, _ := time.Parse(time.RFC3339Nano, d.ObservedAt)
			if observation == nil || at.After(observation.At) {
				header := http.Header(d.Headers)
				observation = &VideoRelayOpsObservation{HTTPStatus: d.HTTPStatus, At: at, RequestID: header.Get("X-Oneapi-Request-Id"), Message: SafeAsyncTaskReason(ExtractUpstreamErrorMessage([]byte(d.Body)))}
			}
		}
	}
	if observation != nil && observation.HTTPStatus > 0 && dispatch != "not_sent" {
		dispatch = "sent"
		attempted = true
		if (task.FailureReason == VideoRelayUnconfirmed || task.FailureReason == VideoRelayTrackingExpired) && observation.HTTPStatus >= 400 {
			phase = "upstream"
		}
		if task.FailureReason == VideoRelayUpstreamRejected && observation.HTTPStatus >= 400 {
			status = observation.HTTPStatus
		}
	}
	meta.Dispatch = dispatch
	message := VideoRelayTaskFailureMessage(task)
	if fact == "delivery" {
		meta.Stage = "storage"
		meta.ReasonCode = change.ErrorMessage
		message = change.ErrorMessage
		phase, status = "internal", http.StatusBadGateway
		meta.Dispatch = "sent"
		attempted = true
	}
	entry := OpsAsyncFailure(meta, status, phase, message)
	if phase == "upstream" {
		entry.ErrorType = "upstream_error"
	}
	entry.UserID = &task.UserID
	entry.APIKeyID = &task.APIKeyID
	entry.GroupID = &task.GroupID
	entry.Platform = PlatformOpenAI
	entry.Model = task.Model
	entry.RequestedModel = task.Model
	entry.RequestPath = "/v1/videos"
	entry.InboundEndpoint = entry.RequestPath
	if attempted {
		entry.AccountID = &task.AccountID
		entry.UpstreamModel = task.UpstreamModel
	}
	if observation != nil && observation.HTTPStatus > 0 && dispatch != "not_sent" {
		code := observation.HTTPStatus
		entry.UpstreamStatusCode = &code
		meta.ObservedRequestID = observation.RequestID
		meta.UpstreamObservedAtMs = observation.At.UnixMilli()
		if observation.Message != "" {
			entry.UpstreamErrorMessage = &observation.Message
		}
	}
	if fact == "generation" && task.SettledAt != nil {
		entry.CreatedAt = *task.SettledAt
	}
	entry.DurationMs = OpsAsyncDuration(task.CreatedAt, entry.CreatedAt)
	s.ops.Report(ctx, nil, entry)
}

func (s *VideoRelayService) confirmLookupWithOps(ctx context.Context, ticket *VideoRelayTask, path string, logs []VideoRelayChargeRecord) (*VideoRelayTask, error) {
	task, err := s.repo.ConfirmLookup(ctx, ticket, path, logs)
	if err == nil && task != nil && task.LateSubmissionEvidenceApplied {
		s.reportVideoFailure(ctx, ticket, task, VideoRelaySettlement{}, 1, "generation")
	}
	return task, err
}

func (s *VideoRelayService) reportLateVideoSubmission(ctx context.Context, sent, task *VideoRelayTask, observation *videoRelayResponseObservation) {
	if task != nil && task.LateSubmissionEvidenceApplied {
		s.reportVideoFailure(ctx, sent, task, VideoRelaySettlement{OpsObservation: videoRelayOpsObservation(observation)}, 1, "generation")
	}
}
