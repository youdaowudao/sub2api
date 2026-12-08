package service

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"
)

type videoRelayDiagnosticKey struct{}

const videoRelayRefundSuffix = " The frozen amount was returned. 冻结金额已退回。"

var videoRelayFailureDetails = []string{
	"The total reference video duration exceeds the output duration. 参考视频总时长超过输出时长。",
	"The requested resolution was not supported. 所请求的分辨率不受支持。",
	"The reference material could not be retrieved. 无法读取参考素材，请检查链接。",
	"The prompt was rejected. 提示词不符合要求。",
	"The content review did not pass. 内容审核未通过。",
	"The total number of reference materials exceeds the limit. Reduce the number and try again. 参考素材总数量超过限制，请减少素材后重试。",
	"This request does not support reference videos. Check the reference settings or choose a compatible model. 本次请求不支持参考视频，请检查参考素材设置或更换支持该参考方式的模型。",
	"This request does not support reference images. Check the reference settings or choose a compatible model. 本次请求不支持参考图，请检查参考素材设置或更换支持该参考方式的模型。",
	"This request does not support reference audio. Check the reference settings or choose a compatible model. 本次请求不支持参考音频，请检查参考素材设置或更换支持该参考方式的模型。",
	"The upstream review flagged possible copyright issues in the generated video. Check and remove the related brand, film, or music elements before retrying. 上游审核提示成片可能涉及版权问题，请检查并移除相关品牌、影视或音乐元素后重试。",
}

const videoRelayQuantityCategory = 5
const videoRelayQuantityPrefix = "The total number of reference materials exceeds the limit (maximum: "

var videoRelayQuantityPhrase = regexp.MustCompile(`(?i)内容数量超过限制|参考素材(?:总)?数量超过(?:限制|上限)|(?:total (?:number of )?)?(?:content|reference material(?:s)?) (?:count|quantity) exceeds? (?:the )?limit|(?:total )?number of reference materials exceeds? (?:the )?limit`)

var videoRelayQuantityLimitPrefix = regexp.MustCompile(`(?i)^\s*(?:上限|limit|maximum)\s*[:：]\s*`)
var videoRelayQuantityLimitField = regexp.MustCompile(`(?i)(?:上限|limit|maximum)\s*[:：]`)

// Return zero for a missing bound and -1 for ambiguous/invalid bounds. Read the
// complete integer from the original string before testing its delimiter: a
// regexp with a delimiter can backtrack to the comma in "12,000个".
func videoRelayQuantityNumber(remainder string) int {
	if len(videoRelayQuantityLimitField.FindAllStringIndex(remainder, 2)) > 1 {
		return -1
	}
	text := strings.TrimLeftFunc(remainder, unicode.IsSpace)
	close := ""
	if after, ok := strings.CutPrefix(text, "（"); ok {
		text = after
		close = "）"
	} else if after, ok := strings.CutPrefix(text, "("); ok {
		text = after
		close = ")"
	}
	prefix := videoRelayQuantityLimitPrefix.FindStringIndex(text)
	if prefix == nil {
		return 0
	}
	text = text[prefix[1]:]
	i := 0
	for i < len(text) && text[i] >= '0' && text[i] <= '9' {
		i++
	}
	if i == 0 || len(remainder)-len(text)+i > 96 {
		return -1
	}
	n, err := strconv.Atoi(text[:i])
	if err != nil || n < 1 || n > videoRelayMaxMaterials {
		return -1
	}
	tail := strings.TrimLeftFunc(text[i:], unicode.IsSpace)
	if close != "" {
		if !strings.HasPrefix(tail, close) {
			return -1
		}
	} else if tail != "" {
		delimiter, size := utf8.DecodeRuneInString(tail)
		if !strings.ContainsRune(",，。;；.）)", delimiter) {
			return -1
		}
		after := strings.TrimLeftFunc(tail[size:], unicode.IsSpace)
		if first, _ := utf8.DecodeRuneInString(after); unicode.IsDigit(first) {
			return -1
		}
	}
	return n
}

func videoRelayQuantityDetail(limit int) string {
	if limit < 1 || limit > videoRelayMaxMaterials {
		return videoRelayFailureDetails[videoRelayQuantityCategory]
	}
	return fmt.Sprintf("%s%d). Reduce the number and try again. 参考素材总数量超过限制（上限：%d），请减少素材后重试。", videoRelayQuantityPrefix, limit, limit)
}

// Only explicit string fields in a complete response participate. Do not search
// arbitrary data, links or metadata, or modify the shared gateway extractor.
func videoRelayFailureMessages(object map[string]json.RawMessage) []string {
	var result []string
	add := func(raw json.RawMessage) {
		if msg := videoRelayString(raw); msg != "" {
			result = append(result, msg)
		}
	}
	if nested, err := decodeVideoRelayObject(object["error"]); err == nil {
		msg := videoRelayString(nested["message"])
		if strings.HasPrefix(msg, "{") {
			if envelope, err := decodeVideoRelayObject([]byte(msg)); err == nil {
				if inner, err := decodeVideoRelayObject(envelope["error"]); err == nil {
					msg = videoRelayString(inner["message"])
				} else {
					msg = ""
				}
			} else {
				msg = ""
			}
		}
		if msg != "" {
			result = append(result, msg)
		}
	} else {
		add(object["error"])
	}
	for _, name := range []string{"detail", "message", "fail_reason"} {
		add(object[name])
	}
	if data, err := decodeVideoRelayObject(object["data"]); err == nil {
		add(data["fail_reason"])
	}
	return result
}

// The classification never determines whether a task should be refunded.
func classifyVideoRelayFailure(body []byte) string {
	object, err := decodeVideoRelayObject(body)
	if err != nil {
		return ""
	}
	return classifyVideoRelayFailureObject(object)
}

func classifyVideoRelayFailureObject(object map[string]json.RawMessage) string {
	category, limit, conflict := -1, 0, false
	for _, msg := range videoRelayFailureMessages(object) {
		found, number := videoRelayFailureCategory(msg)
		if found == -2 || found >= 0 && category >= 0 && found != category {
			return ""
		}
		if found < 0 {
			continue
		}
		category = found
		if number < 0 || number > 0 && limit > 0 && number != limit {
			conflict = true
		}
		if number > 0 {
			limit = number
		}
	}
	if category == videoRelayQuantityCategory {
		if conflict {
			limit = 0
		}
		return videoRelayQuantityDetail(limit)
	}
	if category >= 0 {
		return videoRelayFailureDetails[category]
	}
	return ""
}

func videoRelayFailureCategory(msg string) (int, int) {
	msg = strings.ToLower(msg)
	has := func(words ...string) bool {
		for _, word := range words {
			if strings.Contains(msg, word) {
				return true
			}
		}
		return false
	}
	quantityMatches := videoRelayQuantityPhrase.FindAllStringIndex(msg, -1)
	candidates := []bool{
		has("reference video", "参考视频") && has("duration", "时长") && has("output", "输出") && has("exceed", "greater than", "longer than", "超过", "大于"),
		has("resolution", "分辨率") && has("unsupported", "not supported", "invalid resolution", "不支持", "无效"),
		has("reference", "参考", "素材") && has("download failed", "failed to download", "failed to fetch", "failed to retrieve", "could not retrieve", "could not be retrieved", "无法读取", "下载失败", "获取失败"),
		has("prompt", "提示词") && has("rejected", "invalid", "not allowed", "不符合", "不合规"),
		has("content review", "content moderation", "content policy", "内容审核", "内容安全") && has("failed", "rejected", "violation", "did not pass", "未通过", "违规", "不通过"),
		len(quantityMatches) > 0,
	}
	category, limit := -1, 0
	for i, ok := range candidates {
		if ok {
			if category >= 0 {
				return -2, 0
			}
			category = i
		}
	}
	if category == videoRelayQuantityCategory {
		for i, at := range quantityMatches {
			// A later explicit quantity phrase is a separate candidate; do
			// not treat its bound as a second field on this clause.
			end := len(msg)
			if i+1 < len(quantityMatches) {
				end = quantityMatches[i+1][0]
			}
			remainder := msg[at[1]:end]
			n := videoRelayQuantityNumber(remainder)
			if n < 0 || n > 0 && limit > 0 && n != limit {
				return category, -1
			}
			if n == 0 {
				continue
			}
			limit = n
		}
	}
	return category, limit
}

const videoRelayConnectionFailureMessage = "The submission connection could not be established. The video request was not sent. The frozen amount was returned. Try again later. 提交连接未建立，本次视频请求未发出，冻结金额已退回，请稍后重试。"

func videoRelayTransportFailureCategory(err error) string {
	var dns *net.DNSError
	var timeout net.Error
	var tlsVerification *tls.CertificateVerificationError
	var tlsHeader tls.RecordHeaderError
	var certInvalid x509.CertificateInvalidError
	var authority x509.UnknownAuthorityError
	var hostname x509.HostnameError
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.As(err, &dns):
		return "dns"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection_refused"
	case errors.As(err, &tlsVerification) || errors.As(err, &tlsHeader) || errors.As(err, &certInvalid) || errors.As(err, &authority) || errors.As(err, &hostname):
		return "tls"
	case errors.As(err, &timeout) && timeout.Timeout():
		return "timeout"
	default:
		return "network_error"
	}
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
	if rest, ok := strings.CutPrefix(message, videoRelayQuantityPrefix); ok {
		digits, _, found := strings.Cut(rest, ").")
		if n, err := strconv.Atoi(digits); found && err == nil && n >= 1 && n <= videoRelayMaxMaterials {
			return message == videoRelayQuantityDetail(n)+videoRelayRefundSuffix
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
