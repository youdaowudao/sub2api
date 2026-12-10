package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
)

// GroupProbeRoutePolicy supplies the existing composite route resolver. The
// group is obtained by the admin handler; no customer route/auth is mounted.
type GroupProbeRoutePolicy func(*service.Group, bool) gin.HandlerFunc

const groupProbeMaxOutputTokens = 4096

var groupProbeDiagnosticReasonCode = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)

func (h *OpenAIGatewayHandler) GroupProbeCompositeResolver() *service.CompositeRouteResolver {
	return h.compositeResolver
}

// NewGroupProbeExecutor installs a private fixed-probe execution adapter.
// Only the ordinary admin group's authenticated route receives this callback.
func NewGroupProbeExecutor(gateway *GatewayHandler, openai *OpenAIGatewayHandler, policy GroupProbeRoutePolicy) admin.GroupTestExecutor {
	type groupProbeBusyKey struct {
		adminID, groupID int64
		protocol, model  string
	}
	var busy sync.Map
	return func(parent context.Context, group *service.Group, adminID int64, model, requestedProtocol string, emit func(service.GroupProbeAttempt)) (result admin.GroupTestComplete) {
		started := time.Now()
		defer func() {
			result.ElapsedMS = time.Since(started).Milliseconds()
			if recover() != nil {
				result = admin.GroupTestComplete{Status: "incomplete", ElapsedMS: result.ElapsedMS, Error: "The probe could not be completed"}
			}
		}()
		if group == nil || !group.IsActive() || group.ID <= 0 || adminID <= 0 || gateway == nil || openai == nil || policy == nil {
			return admin.GroupTestComplete{Status: "not_applicable", Error: "A valid active group and administrator login are required"}
		}
		protocol, err := groupProbeProtocol(group, requestedProtocol)
		if err != nil {
			return admin.GroupTestComplete{Status: "not_applicable", Error: "The specified interface is not available for this group"}
		}
		if service.GroupProbeModelReason(group.Platform, model) != "" {
			return admin.GroupTestComplete{Status: "not_applicable", Error: "This model is not an ordinary text model"}
		}
		key := groupProbeBusyKey{adminID, group.ID, protocol, model}
		if _, loaded := busy.LoadOrStore(key, struct{}{}); loaded {
			return admin.GroupTestComplete{Status: "not_applicable", Error: "该模型在此分组和接口已有测试进行，本次未发起。请等该模型测试结束后再测。"}
		}
		defer busy.Delete(key)

		// Keep only the lifetime of the management request, not its customer/
		// management header, identity, or authentication context values.
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		stop := context.AfterFunc(parent, cancel)
		defer stop()
		if parent.Err() != nil {
			return admin.GroupTestComplete{Status: "incomplete", Error: "Request was canceled"}
		}
		session := "group-probe-" + uuid.NewString()
		trace := service.NewGroupProbeTrace(group, session, emit)
		defer trace.ConfirmTerminal(false, "No complete text response was confirmed")
		ctx = service.WithGroupProbeTrace(ctx, trace)
		ctx = context.WithValue(ctx, ctxkey.Group, group)
		ctx = context.WithValue(ctx, ctxkey.RequestID, session)
		probe := &groupProbeRun{adminID: adminID, trace: trace, session: session}
		actor := gatewayTextActor{probe: probe, group: group, groupID: &group.ID}

		path, template, body, err := fixedGroupProbeRequest(group, model, protocol, session)
		if err != nil {
			return admin.GroupTestComplete{Status: "not_applicable", Error: "This model cannot be tested with the specified interface"}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, path, bytes.NewReader(body))
		if err != nil {
			return admin.GroupTestComplete{Status: "not_applicable", Error: "Invalid test interface"}
		}
		req.Header.Set("Content-Type", "application/json")
		if protocol == groupProbeMessages {
			req.Header.Set("Anthropic-Version", "2023-06-01")
		}
		// Ordinary group route normalization and model allowlist are used
		// with the explicitly validated group. A private route template
		// preserves FullPath, Gemini params, and original writer behavior.
		engine := gin.New()
		chain := []gin.HandlerFunc{InboundEndpointMiddleware(), middleware2.GroupModelAllowlistForGroup(group)}
		if group.Platform == service.PlatformAntigravity {
			chain = append(chain, middleware2.ForcePlatform(service.PlatformAntigravity))
		} else {
			chain = append(chain, policy(group, protocol == groupProbeGemini))
		}
		chain = append(chain, func(c *gin.Context) {
			platform := effectiveAPIKeyPlatformForGroup(c, group)
			if group.Platform == service.PlatformAntigravity {
				platform = service.PlatformAntigravity
			}
			// Resolver may select a different actual model. Never send a
			// known media model through this fixed-text route.
			if mapped, ok := service.ResolvedUpstreamModelFromContext(c.Request.Context()); ok && service.GroupProbeModelReason(platform, mapped) != "" {
				c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "The selected route points to a non-text model"}})
				return
			}
			if protocol == groupProbeGemini {
				gateway.geminiV1BetaModelsForActor(c, actor)
				return
			}
			useOpenAI := domain.UsesOpenAIGateway(platform)
			switch protocol {
			case groupProbeMessages:
				if useOpenAI {
					openai.messagesForActor(c, actor)
				} else {
					gateway.messagesForActor(c, actor)
				}
			case groupProbeResponses:
				if useOpenAI {
					openai.responsesForGroupProbe(c, actor)
				} else {
					gateway.responsesForActor(c, actor)
				}
			case groupProbeChat:
				if useOpenAI {
					openai.chatCompletionsForActor(c, actor)
				} else {
					gateway.chatCompletionsForActor(c, actor)
				}
			}
		})
		engine.POST(template, chain...)
		writer := newGroupProbeWriter(ctx)
		engine.ServeHTTP(writer, req)
		rows, pathComplete := trace.Snapshot()
		if err := ctx.Err(); err != nil {
			message := "测试请求已取消"
			if errors.Is(err, context.DeadlineExceeded) {
				message = "测试请求已超时"
			}
			result = admin.GroupTestComplete{Status: "incomplete", Error: message}
		} else if reason := trace.BlockedReason(); reason != "" {
			result = admin.GroupTestComplete{Status: "not_applicable", Error: reason}
		} else {
			result = groupProbeOutcome(writer, rows, pathComplete && ctx.Err() == nil, protocol)
		}
		trace.ConfirmTerminal(result.Status == "success" || result.Status == "retry_success" || result.Status == "switch_success", result.Error)
		return result
	}
}

func fixedGroupProbeRequest(group *service.Group, model, protocol, session string) (path, template string, body []byte, err error) {
	if service.GroupProbeModelReason(group.Platform, model) != "" {
		return "", "", nil, errors.New("model is not an ordinary text model")
	}
	var payload any
	switch protocol {
	case groupProbeMessages:
		path = EndpointMessages
		payload = map[string]any{"model": model, "max_tokens": groupProbeMaxOutputTokens, "stream": false, "messages": []map[string]string{{"role": "user", "content": "hi"}}}
	case groupProbeResponses:
		path = EndpointResponses
		payload = map[string]any{"model": model, "input": "hi", "max_output_tokens": groupProbeMaxOutputTokens, "stream": false, "prompt_cache_key": session}
	case groupProbeChat:
		path = EndpointChatCompletions
		payload = map[string]any{"model": model, "max_tokens": groupProbeMaxOutputTokens, "stream": false, "messages": []map[string]string{{"role": "user", "content": "hi"}}}
	case groupProbeGemini:
		if !service.IsSafeGeminiModelPathSegment(model) {
			return "", "", nil, errors.New("invalid model")
		}
		path = EndpointGeminiModels + "/" + url.PathEscape(model) + ":generateContent"
		template = EndpointGeminiModels + "/*modelAction"
		payload = map[string]any{"contents": []any{map[string]any{"role": "user", "parts": []any{map[string]string{"text": "hi"}}}}, "generationConfig": map[string]any{"maxOutputTokens": groupProbeMaxOutputTokens}}
	default:
		return "", "", nil, errors.New("invalid protocol")
	}
	if template == "" {
		template = path
	}
	if group.Platform == service.PlatformAntigravity {
		path = "/antigravity" + path
		template = "/antigravity" + template
	}
	body, err = json.Marshal(payload)
	return
}

type groupProbeWriter struct {
	header  http.Header
	status  int
	size    int
	capture bytes.Buffer
	done    <-chan bool
}

func newGroupProbeWriter(ctx context.Context) *groupProbeWriter {
	ch := make(chan bool, 1)
	context.AfterFunc(ctx, func() { close(ch) })
	return &groupProbeWriter{header: make(http.Header), done: ch}
}
func (w *groupProbeWriter) Header() http.Header { return w.header }
func (w *groupProbeWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}
func (w *groupProbeWriter) Write(p []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	w.size += len(p)
	// Preserve Writer.Size without retaining an arbitrary upstream body.
	// Only a short terminal JSON response is needed to establish text success.
	if w.capture.Len()+len(p) <= 64<<10 {
		_, _ = w.capture.Write(p)
	}
	return len(p), nil
}
func (w *groupProbeWriter) Flush()                   { w.WriteHeader(http.StatusOK) }
func (w *groupProbeWriter) CloseNotify() <-chan bool { return w.done }

func groupProbeOutcome(writer *groupProbeWriter, rows []service.GroupProbeAttempt, pathComplete bool, protocol string) admin.GroupTestComplete {
	result := admin.GroupTestComplete{Status: "failure"}
	if len(rows) == 0 {
		if writer.status >= 400 {
			if writer.status == http.StatusBadRequest || writer.status == http.StatusForbidden {
				result.Status = "not_applicable"
			}
			result.Error = service.SanitizeGroupProbeError(gjson.GetBytes(writer.capture.Bytes(), "error.message").String())
			if result.Error == "" {
				result.Error = "No inference request was sent"
			}
		}
		if writer.status < 400 {
			result.Status = "incomplete"
			result.Error = "No verified inference request was observed"
		}
		return result
	}
	last := rows[len(rows)-1]
	result.AccountID, result.AccountName, result.UpstreamModel = last.AccountID, last.AccountName, last.UpstreamModel
	if last.Status == "transport_unconfirmed" || last.Status == "dispatching" || last.Status == "http_accepted" || !pathComplete {
		result.Status = "incomplete"
		result.Error = "The upstream attempt or route could not be fully confirmed"
		return result
	}
	if last.Status != "forward_complete" {
		result.Error = last.Error
		if result.Error == "" {
			result.Error = "Upstream request failed"
		}
		return result
	}
	if writer.status < 200 || writer.status >= 300 {
		result.Status = "incomplete"
		result.Error = fmt.Sprintf("测试响应状态未确认成功（HTTP %d），本次未确认完整回答。", writer.status)
		return result
	}
	if writer.capture.Len() != writer.size {
		result.Status = "incomplete"
		result.Error = "响应超过本次测试可核对的大小，未确认完整结果。"
		return result
	}
	if complete, reason := groupProbeCompleteTextReason(writer.capture.Bytes(), protocol); !complete {
		result.Status = "incomplete"
		result.Error = service.SanitizeGroupProbeError(reason)
		return result
	}
	result.Status = "success"
	if len(rows) > 1 {
		result.Status = "retry_success"
		for _, r := range rows[:len(rows)-1] {
			if r.AccountID != last.AccountID || r.GroupID != last.GroupID {
				result.Status = "switch_success"
				break
			}
		}
	}
	return result
}

// A syntactically valid 2xx payload with partial text is not a completed
// inference. Evaluate the response schema of the actual customer-facing
// protocol: normal text termination and a real text block are both required.
func groupProbeCompleteText(body []byte, protocol string) bool {
	complete, _ := groupProbeCompleteTextReason(body, protocol)
	return complete
}

func groupProbeCompleteTextReason(body []byte, protocol string) (bool, string) {
	if !gjson.ValidBytes(body) {
		return false, "上游响应格式无法解析，本次未确认完整回答。可勾选此模型重试。"
	}
	root := gjson.ParseBytes(body)
	// Only bounded protocol reason codes are displayable. Arbitrary error
	// strings can contain serialized bodies, headers or other private data.
	diagnosticReason := func(value gjson.Result) string {
		if value.Type != gjson.String || !groupProbeDiagnosticReasonCode.MatchString(value.String()) {
			return ""
		}
		return value.String()
	}
	if errorValue := root.Get("error"); errorValue.Exists() && errorValue.Type != gjson.Null {
		return false, "上游响应包含错误信息，本次未确认完整回答。"
	}
	stopReason := func(reason string) string {
		switch reason {
		case "MAX_TOKENS", "max_tokens", "max_output_tokens", "length":
			return fmt.Sprintf("上游报告达到输出上限，本次回答未完成。测试请求的默认预算为 %d token；可勾选此模型重新测试。", groupProbeMaxOutputTokens)
		case "SAFETY", "RECITATION", "PROHIBITED_CONTENT", "BLOCKLIST", "SPII", "IMAGE_SAFETY", "content_filter", "refusal":
			return "上游因内容策略未提供完整回答（" + reason + "），本次未确认成功。"
		default:
			if reason == "" {
				reason = "未提供结束原因"
			}
			return "上游未正常结束回答（" + service.SanitizeGroupProbeError(reason) + "），本次未确认成功。"
		}
	}
	noText := "上游没有返回可用的文本回答，本次未确认成功。可勾选此模型重试。"
	text := false
	thought := false
	refusal := false
	switch protocol {
	case groupProbeChat:
		choices := root.Get("choices").Array()
		if len(choices) == 0 {
			return false, noText
		}
		for _, choice := range choices {
			if choice.Get("finish_reason").String() != "stop" {
				return false, stopReason(diagnosticReason(choice.Get("finish_reason")))
			}
			refusal = refusal || choice.Get("message.refusal").String() != ""
			thought = thought || choice.Get("message.reasoning_content").String() != "" || choice.Get("message.reasoning").String() != ""
			content := choice.Get("message.content")
			if content.Type == gjson.String && strings.TrimSpace(content.String()) != "" {
				text = true
			}
		}
	case groupProbeMessages:
		reason := root.Get("stop_reason").String()
		if reason != "end_turn" && reason != "stop_sequence" {
			return false, stopReason(diagnosticReason(root.Get("stop_reason")))
		}
		for _, content := range root.Get("content").Array() {
			thought = thought || content.Get("type").String() == "thinking" || content.Get("type").String() == "redacted_thinking"
			refusal = refusal || content.Get("type").String() == "refusal"
			if content.Get("type").String() == "text" && strings.TrimSpace(content.Get("text").String()) != "" {
				text = true
			}
		}
	case groupProbeResponses:
		if root.Get("status").String() != "completed" {
			reason := diagnosticReason(root.Get("incomplete_details.reason"))
			if reason == "" {
				reason = diagnosticReason(root.Get("status"))
			}
			return false, stopReason(reason)
		}
		if details := root.Get("incomplete_details"); details.Exists() && details.Type != gjson.Null {
			return false, stopReason(diagnosticReason(details.Get("reason")))
		}
		for _, output := range root.Get("output").Array() {
			if status := output.Get("status").String(); status != "" && status != "completed" {
				return false, stopReason(diagnosticReason(output.Get("status")))
			}
			thought = thought || output.Get("type").String() == "reasoning"
			for _, content := range output.Get("content").Array() {
				refusal = refusal || content.Get("type").String() == "refusal"
				if content.Get("type").String() == "output_text" && strings.TrimSpace(content.Get("text").String()) != "" {
					text = true
				}
			}
		}
		if root.Get("output_text").Type == gjson.String && strings.TrimSpace(root.Get("output_text").String()) != "" {
			text = true
		}
	case groupProbeGemini:
		if reason := root.Get("promptFeedback.blockReason").String(); reason != "" && reason != "BLOCK_REASON_UNSPECIFIED" {
			detail := diagnosticReason(root.Get("promptFeedback.blockReason"))
			if detail == "" {
				return false, "上游因内容策略未提供完整回答，本次未确认成功。"
			}
			return false, "上游因内容策略未提供完整回答（" + service.SanitizeGroupProbeError(detail) + "），本次未确认成功。"
		}
		candidates := root.Get("candidates").Array()
		if len(candidates) == 0 {
			return false, noText
		}
		for _, candidate := range candidates {
			if candidate.Get("finishReason").String() != "STOP" {
				return false, stopReason(diagnosticReason(candidate.Get("finishReason")))
			}
			for _, part := range candidate.Get("content.parts").Array() {
				thought = thought || part.Get("thought").Bool()
				if !part.Get("thought").Bool() && strings.TrimSpace(part.Get("text").String()) != "" {
					text = true
				}
			}
		}
	default:
		return false, "无法按本次测试接口核对响应格式，本次未确认成功。"
	}
	if text {
		return true, ""
	}
	if refusal {
		return false, stopReason("refusal")
	}
	if thought {
		return false, "上游仅返回思考内容，没有可用的文本回答，本次未确认成功。可勾选此模型重试。"
	}
	return false, noText
}
