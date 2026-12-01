//go:build unit

package service

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestVideoRelayQuantityFailureDetails(t *testing.T) {
	for _, fixture := range []struct{ body, want string }{
		{`{"id":"fixture-task","status":"failed","error":{"message":"内容数量超过限制（上限：12），请调整数量后重试。https://fixture.invalid/private"}}`, "上限：12"},
		{`{"id":"fixture-task","status":"failed","message":"generation failed","fail_reason":"内容数量超过限制（上限：9）"}`, "上限：9"},
		{`{"id":"fixture-task","status":"failed","data":{"fail_reason":"content count exceeds limit (limit: 20)"}}`, "上限：20"},
		{`{"id":"fixture-task","status":"failed","error":"内容数量超过限制（上限：999）"}`, "参考素材总数量超过限制，请减少素材后重试"},
		{`{"id":"fixture-task","status":"failed","error":{"message":"内容数量超过限制（上限：12）"},"fail_reason":"内容数量超过限制（上限：9）"}`, "参考素材总数量超过限制，请减少素材后重试"},
		{`{"id":"fixture-task","status":"failed","error":"内容数量超过限制（上限：12,000）"}`, "参考素材总数量超过限制，请减少素材后重试"},
		{`{"id":"fixture-task","status":"failed","error":"内容数量超过限制（上限：12，000）"}`, "参考素材总数量超过限制，请减少素材后重试"},
		{`{"id":"fixture-task","status":"failed","error":"内容数量超过限制（上限：12，上限：9）"}`, "参考素材总数量超过限制，请减少素材后重试"},
		{`{"id":"fixture-task","status":"failed","error":"内容数量超过限制（上限：12.5）"}`, "参考素材总数量超过限制，请减少素材后重试"},
		{`{"id":"fixture-task","status":"failed","error":"内容数量超过限制（上限：12,000个）"}`, "参考素材总数量超过限制，请减少素材后重试"},
		{`{"id":"fixture-task","status":"failed","error":"内容数量超过限制（上限：12，000个）"}`, "参考素材总数量超过限制，请减少素材后重试"},
		{`{"id":"fixture-task","status":"failed","error":"内容数量超过限制 上限：12, 000个"}`, "参考素材总数量超过限制，请减少素材后重试"},
		{`{"id":"fixture-task","status":"failed","error":"内容数量超过限制` + strings.Repeat(" ", 86) + `上限：12000个"}`, "参考素材总数量超过限制，请减少素材后重试"},
		{`{"id":"fixture-task","status":"failed","error":"内容数量超过限制 上限：12，请调整数量"}`, "上限：12"},
	} {
		reply, err := parseVideoRelayReply([]byte(fixture.body), "fixture-task")
		require.NoError(t, err)
		require.Equal(t, VideoRelayStatusFailed, reply.Status)
		message := videoRelayConfirmedFailure(reply.FailureDetail, VideoRelayUpstreamFailed)
		task := &VideoRelayTask{BillingState: VideoRelayRefunded, FailureReason: VideoRelayUpstreamFailed, ErrorMessage: message}
		require.Contains(t, VideoRelayTaskFailureMessage(task), fixture.want)
		require.NotContains(t, VideoRelayTaskFailureMessage(task), "fixture.invalid")
		task.ErrorMessage += " private-marker"
		require.NotContains(t, VideoRelayTaskFailureMessage(task), "private-marker")
	}
	for _, raw := range []string{`{"id":"fixture-task","status":"failed","metadata":{"message":"内容数量超过限制（上限：12）"}}`, `{"id":"fixture-task","status":"failed","error":{"message":"内容数量超过限制（上限：12）"},"fail_reason":"prompt rejected"}`} {
		reply, err := parseVideoRelayReply([]byte(raw), "fixture-task")
		require.NoError(t, err)
		require.Empty(t, reply.FailureDetail)
	}
}

func TestVideoRelayTransportFailureMessage(t *testing.T) {
	now := time.Now()
	const message = "The submission connection could not be established. The video request was not sent. The frozen amount was returned. Try again later. 提交连接未建立，本次视频请求未发出，冻结金额已退回，请稍后重试。"
	task := &VideoRelayTask{BillingState: VideoRelayRefunded, FailureReason: VideoRelayNotSent, ErrorMessage: message, SentAt: &now}
	require.Equal(t, message, VideoRelayTaskFailureMessage(task))
	task.UpstreamRequestID = "fixture-request"
	require.NotEqual(t, message, VideoRelayTaskFailureMessage(task))
	task.UpstreamRequestID = ""
	task.SentAt = nil
	require.NotEqual(t, message, VideoRelayTaskFailureMessage(task))
}
