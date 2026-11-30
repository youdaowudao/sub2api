package service

import (
	"context"
	"fmt"
	"strings"
)

type videoRelayDiagnosticKey struct{}

const videoRelayRefundSuffix = " The frozen amount was returned. 冻结金额已退回。"

var videoRelayFailureDetails = []string{
	"The total reference video duration exceeds the output duration. 参考视频总时长超过输出时长。",
	"The requested resolution was not supported. 所请求的分辨率不受支持。",
	"The reference material could not be retrieved. 无法读取参考素材，请检查链接。",
	"The prompt was rejected. 提示词不符合要求。",
	"The content review did not pass. 内容审核未通过。",
}

// The classification never determines whether a task should be refunded.
// Use only after the existing response/evidence contract establishes failure.
func classifyVideoRelayFailure(body []byte) string {
	msg := strings.ToLower(extractUpstreamErrorMessage(body))
	if msg == "" {
		return ""
	}
	has := func(words ...string) bool {
		for _, word := range words {
			if strings.Contains(msg, word) {
				return true
			}
		}
		return false
	}
	candidates := []bool{
		has("reference video", "参考视频") && has("duration", "时长") && has("output", "输出") && has("exceed", "greater than", "longer than", "超过", "大于"),
		has("resolution", "分辨率") && has("unsupported", "not supported", "invalid resolution", "不支持", "无效"),
		has("reference", "参考", "素材") && has("download failed", "failed to download", "failed to fetch", "failed to retrieve", "could not retrieve", "could not be retrieved", "无法读取", "下载失败", "获取失败"),
		has("prompt", "提示词") && has("rejected", "invalid", "not allowed", "不符合", "不合规"),
		has("content review", "content moderation", "content policy", "内容审核", "内容安全") && has("failed", "rejected", "violation", "did not pass", "未通过", "违规", "不通过"),
	}
	result := ""
	for i, ok := range candidates {
		if ok {
			if result != "" {
				return ""
			}
			result = videoRelayFailureDetails[i]
		}
	}
	return result
}
func videoRelayConfirmedFailure(detail, reason string) string {
	if detail != "" {
		return detail + videoRelayRefundSuffix
	}
	return VideoRelayFailureMessage(reason)
}
func isVideoRelayFixedFailure(message string) bool {
	for _, detail := range videoRelayFailureDetails {
		if message == detail+videoRelayRefundSuffix {
			return true
		}
	}
	return false
}
func withVideoRelayDiagnostic(ctx context.Context, status int, body []byte) context.Context {
	detail := classifyVideoRelayFailure(body)
	if detail == "" {
		detail = "Upstream video response. 上游视频响应。"
	}
	return context.WithValue(ctx, videoRelayDiagnosticKey{}, fmt.Sprintf("Video upstream HTTP %d: %s", status, detail))
}

// Do not change the original response or keyword used for health decisions.
func withVideoRelayDiagnosticSuffix(ctx context.Context, suffix string) context.Context {
	if safe, ok := ctx.Value(videoRelayDiagnosticKey{}).(string); ok {
		return context.WithValue(ctx, videoRelayDiagnosticKey{}, safe+suffix)
	}
	return ctx
}
func videoRelayDiagnosticText(ctx context.Context, original string) string {
	if safe, ok := ctx.Value(videoRelayDiagnosticKey{}).(string); ok {
		return safe
	}
	return original
}
