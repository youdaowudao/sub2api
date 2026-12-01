package service

import (
	"context"
	"errors"
	"net/http"
)

var ErrVideoRelayListCursor = errors.New("invalid video list cursor")

// VideoRelayListFilter is built from the authenticated scope, not a caller-
// supplied owner ID. API requests always specify the authenticated key.
type VideoRelayListFilter struct {
	UserID, APIKeyID int64
	Web, Active      bool
	TaskID, After    string
	Limit            int
}

type VideoRelayListRow struct {
	Task          VideoRelayTask
	KeyName       string
	KeyDeleted    bool
	Amount        string
	QueuePosition *int64
}

type VideoRelayListPage struct {
	Rows       []VideoRelayListRow
	HasMore    bool
	ServerTime int64
}

// Keep read-only list and user ownership separate from the existing relay
// repository contract; original task submission and tracking are unchanged.
type VideoRelayListRepository interface {
	ListVideoRelay(context.Context, VideoRelayListFilter) (VideoRelayListPage, error)
	GetByUser(context.Context, string, int64) (*VideoRelayTask, error)
}

func videoRelayListUnavailable() *VideoRelayError {
	return &VideoRelayError{Status: http.StatusServiceUnavailable, Code: "api_error", Message: "The video service is temporarily unavailable. Try again later. 视频服务暂不可用，请稍后再试。"}
}

func (s *VideoRelayService) List(ctx context.Context, filter VideoRelayListFilter) (VideoRelayListPage, *VideoRelayError) {
	repo, ok := s.repo.(VideoRelayListRepository)
	if !ok {
		return VideoRelayListPage{}, videoRelayListUnavailable()
	}
	page, err := repo.ListVideoRelay(ctx, filter)
	if errors.Is(err, ErrVideoRelayListCursor) {
		return VideoRelayListPage{}, invalidVideoRelayRequest("Invalid list cursor. Return to the first page and try again. 分页位置无效，请返回第一页再试。")
	}
	if err != nil {
		return VideoRelayListPage{}, videoRelayListUnavailable()
	}
	return page, nil
}

func (s *VideoRelayService) GetOwnedByUser(ctx context.Context, userID int64, id string) (*VideoRelayTask, *VideoRelayError) {
	notFound := &VideoRelayError{Status: http.StatusNotFound, Code: "not_found_error", Message: "Video request not found. 找不到这个视频任务。"}
	if userID <= 0 || !ValidVideoRelayTaskID(id) {
		return nil, notFound
	}
	repo, ok := s.repo.(VideoRelayListRepository)
	if !ok {
		return nil, videoRelayListUnavailable()
	}
	task, err := repo.GetByUser(ctx, id, userID)
	if errors.Is(err, ErrVideoRelayNotFound) {
		return nil, notFound
	}
	if err != nil {
		return nil, videoRelayListUnavailable()
	}
	return task, nil
}

func (row VideoRelayListRow) DisplayStage() string {
	return VideoRelayDisplayStage(&row.Task, row.QueuePosition != nil)
}

// VideoRelayDisplayStage shares status semantics without requiring a queue-position query.
func VideoRelayDisplayStage(task *VideoRelayTask, queueActive bool) string {
	if task.BillingState == VideoRelayCharged {
		return "completed"
	}
	if task.BillingState == VideoRelayRefunded {
		return "refunded"
	}
	if task.SentAt == nil {
		if task.QueuePending {
			if queueActive {
				return "local_queued"
			}
			return "local_timeout"
		}
		return "not_sent_processing"
	}
	if !ValidVideoRelayUpstreamTaskID(task.UpstreamTaskID) {
		return "confirming"
	}
	if task.Status == VideoRelayStatusInProgress {
		return "generating"
	}
	return "accepted"
}
