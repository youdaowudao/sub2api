package service

import (
	"context"
	"errors"
	"time"
)

var (
	ErrVideoRelayQueueBillingConfig = errors.New("video queue billing configuration changed")
	ErrVideoRelayQueuePermission    = errors.New("video queue permission or route changed")
	ErrVideoRelayQueueBusy          = errors.New("video queue source temporarily unavailable")
	ErrVideoRelayQueueUserBusy      = errors.New("video queue user concurrency busy")
)

// Queue operations are separate from the original tracking repository. A claim
// owns a bounded lease, not authority to send or settle a different order.
type VideoRelayQueueRepository interface {
	ClaimQueue(context.Context) (*VideoRelayTask, error)
	FinishQueue(context.Context, *VideoRelayTask, time.Duration, bool) error
	AcquireQueueSend(context.Context, *VideoRelayTask, func(*VideoRelayQueueSources) error) (*VideoRelayTask, error)
}

// Inline material is read only after the separate, non-authorizing preparation
// succeeds. Neither a preparation nor a payload read grants permission to send.
type VideoRelayInlineQueueRepository interface {
	PrepareQueueInline(context.Context, *VideoRelayTask) (*VideoRelayQueueSources, error)
	ReadQueueInline(context.Context, *VideoRelayTask) (string, error)
	ClearQueueInlineOrphans(context.Context) error
}

type VideoRelayQueueSources struct {
	Now                 time.Time
	User                *User
	Key                 *APIKey
	Group               *Group
	Account             *Account
	Parent              *Account
	Channel             *Channel
	AllowedGroup        bool
	BoundAccount        bool
	ForwardedIPSettings map[string]string // shared security policy from the same authorization read
	FixedAdmission      *VideoRelayEvidenceContract
}

const (
	videoRelayQueueTimeoutMessage    = "The video was not sent before the queue timeout. The frozen amount was returned. 视频排队超时，未发出，冻结金额已退回。"
	videoRelayQueuePermissionMessage = "Video submission permission or route configuration changed before sending. The frozen amount was returned. 发送前权限或线路配置已变化，视频未发出，冻结金额已退回。"
	videoRelayQueueUserBusyMessage   = "Your concurrency limit was busy when the video was ready to send. The video was not sent and the frozen amount was returned. 轮到发送时您的并发额度已满，视频未发出，冻结金额已退回，请稍后重试。"
)

func VideoRelayTaskFailureMessage(task *VideoRelayTask) string {
	if task.BillingState == VideoRelayRefunded && (task.FailureReason == VideoRelayUpstreamRejected || task.FailureReason == VideoRelayUpstreamFailed) && isVideoRelayFixedFailure(task.ErrorMessage) {
		return task.ErrorMessage
	}
	if task.BillingState == VideoRelayRefunded && task.FailureReason == VideoRelayNotSent && task.SentAt != nil && task.UpstreamTaskID == "" && task.UpstreamRequestID == "" && task.ErrorMessage == videoRelayConnectionFailureMessage {
		return task.ErrorMessage
	}
	if task.BillingState == VideoRelayRefunded && task.FailureReason == VideoRelayNotSent && task.SentAt == nil && task.UpstreamTaskID == "" && task.UpstreamRequestID == "" {
		switch task.ErrorMessage {
		case videoRelayQueueTimeoutMessage, videoRelayQueuePermissionMessage, videoRelayQueueUserBusyMessage, videoRelayQueueBillingConfigMessage:
			return task.ErrorMessage
		}
	}
	return VideoRelayFailureMessage(task.FailureReason)
}

const videoRelayQueueBillingConfigMessage = "Reference billing configuration or limit changed. The request was not sent and the frozen amount was returned. 参考计费配置或上限变化，本次未提交、已退回冻结金额。"
