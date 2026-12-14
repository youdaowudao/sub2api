package service

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

func ValidReasoningProbe(probe string) bool {
	switch probe {
	case "none", "minimal", "low", "medium", "high", "xhigh", "max", "codex_direct", "codex_update", "api_persistent", "compare":
		return true
	}
	return false
}

type reasoningProbeTarget struct {
	account, credential      *Account
	model, url, token, proxy string
	chat, oauth              bool
	levels                   []string
}

func (s *AccountTestService) prepareReasoningProbe(c *gin.Context, a *Account, model, probe string) (reasoningProbeTarget, error) {
	t := reasoningProbeTarget{account: a, credential: a}
	if !a.IsOpenAI() || a.IsSyntheticUITest() || a.IsOpenAIAgentIdentity() || !a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatCompletions) ||
		(a.Type != AccountTypeAPIKey && a.Type != AccountTypeOAuth && !a.IsCredentialShadow()) ||
		GroupProbeModelReason(a.Platform, model) != "" || !a.IsModelSupported(model) {
		return t, errors.New("该账号或模型不支持普通文本推理测试，请检查账号类型和已保存模型后重试")
	}
	t.chat = shouldForwardOpenAIResponsesViaRawChatCompletions(a)
	t.model = resolveOpenAIAccountUpstreamModelForRequest(a, model, false)
	if GroupProbeModelReason(a.Platform, t.model) != "" || isOpenAIQuickSpeechTarget(t.model) {
		return t, errors.New("实际目标不适用文本推理测试，请检查模型映射后重试")
	}
	if !ValidReasoningProbe(probe) {
		return t, errors.New("请重新选择推理档位")
	}
	if meta, ok := a.GetUpstreamModelMetadata(t.model); ok {
		t.levels = meta.SupportedReasoningLevels
		if meta.Reasoning != nil && !*meta.Reasoning {
			t.levels = []string{"none"}
		}
	}
	switch probe {
	case "codex_direct", "codex_update", "api_persistent", "compare":
		if t.chat || openai.GPT63ModelID(t.model) == "" {
			return t, errors.New("持续测试需要实际目标为 GPT-6.3 Astra 的 Responses 接口，请改测普通档或核对模型与协议")
		}
	default:
		if len(t.levels) > 0 && !slices.Contains(t.levels, probe) {
			return t, fmt.Errorf("实际型号 %s 的已保存档位没有 %s，请重新选择或核对模型目录", t.model, probe)
		}
		if err := openai.ValidateGPT61ReasoningEffort(t.model, probe); err != nil {
			return t, err
		}
	}
	if a.IsCredentialShadow() {
		resolved, err := resolveCredentialAccount(c.Request.Context(), s.accountRepo, a)
		if err != nil || resolved == nil {
			return t, errors.New("无法取得关联账号凭据，请检查账号关联后重试")
		}
		t.credential = resolved
		c.Set("account_test_error_identity", resolved)
	}
	cred := t.credential
	if !cred.IsOpenAI() || cred.IsOpenAIAgentIdentity() || cred.IsSyntheticUITest() {
		return t, errors.New("该凭据账号不支持推理测试，请选择普通 OpenAI 账号")
	}
	switch cred.Type {
	case AccountTypeOAuth:
		if probe == "api_persistent" || t.chat {
			return t, errors.New("该测试需要公开 API，请改用 Codex 方式或选择 API Key 账号")
		}
		t.oauth = true
		t.token = cred.GetOpenAIAccessToken()
		t.url = chatgptCodexAPIURL
	case AccountTypeAPIKey:
		t.token = cred.GetOpenAIProtocolAPIKey()
		base, err := s.validateUpstreamBaseURL(cred.GetOpenAIBaseURL())
		if err != nil {
			return t, errors.New("上游地址校验失败，请检查账号地址后重试")
		}
		t.url = buildOpenAIResponsesURLForPlatform(cred.Platform, base)
		if t.chat {
			t.url = buildOpenAIChatCompletionsURL(base)
		}
	default:
		return t, errors.New("请选择 OpenAI API Key 或 OAuth 账号")
	}
	if t.token == "" {
		return t, errors.New("无法取得账号凭据，请检查授权后重试")
	}
	if a.ProxyID != nil {
		if a.Proxy == nil {
			return t, errors.New("账号代理不可用，请检查代理后重试")
		}
		t.proxy = a.Proxy.URL()
	}
	return t, nil
}

type reasoningProbeResult struct {
	Probe    string `json:"probe"`
	Model    string `json:"model"`
	Sent     string `json:"sent"`
	Returned string `json:"returned,omitempty"`
	Effort   string `json:"effort,omitempty"`
	Deadline string `json:"deadline,omitempty"`
	Status   string `json:"status"`
	Detail   string `json:"detail,omitempty"`
}

func (t reasoningProbeTarget) payload(probe string) (map[string]any, string) {
	if t.chat {
		p := createOpenAIChatCompletionsTestPayload(t.model, "hi")
		p["reasoning_effort"] = probe
		return p, "reasoning_effort=" + probe
	}
	p := createOpenAITestPayload(t.model, t.oauth)
	switch probe {
	case "codex_update":
		p["reasoning"] = map[string]string{"effort": "high"}
		input, ok := p["input"].([]map[string]any)
		if !ok || len(input) == 0 {
			return nil, ""
		}
		p["input"] = append([]map[string]any{{"type": "configuration_update", "reasoning": map[string]string{"effort": "disabled"}}}, input...)
		return p, "reasoning.effort=high → input.configuration_update.reasoning.effort=disabled"
	case "api_persistent":
		p["reasoning"] = map[string]any{"experimental": map[string]any{"persistent": map[string]string{"deadline": "24h"}}}
		p["tools"] = []map[string]string{{"type": "clock"}}
		return p, "reasoning.experimental.persistent.deadline=24h + clock"
	case "codex_direct":
		probe = "disabled"
	}
	p["reasoning"] = map[string]string{"effort": probe}
	return p, "reasoning.effort=" + probe
}

func (s *AccountTestService) testReasoningProbe(c *gin.Context, a *Account, model, probe string) error {
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("X-Accel-Buffering", "no")
	t, err := s.prepareReasoningProbe(c, a, model, probe)
	if err != nil {
		return s.sendErrorAndEnd(c, err.Error())
	}
	emit := func(event TestEvent) error {
		if err := c.Request.Context().Err(); err != nil {
			return err
		}
		data, err := json.Marshal(event)
		if err != nil {
			return err
		}
		if _, err = fmt.Fprintf(c.Writer, "data: %s\n\n", data); err != nil {
			return err
		}
		return http.NewResponseController(c.Writer).Flush()
	}
	if err := emit(TestEvent{Type: "test_start", Model: model}); err != nil {
		return err
	}
	probes := []string{probe}
	if probe == "compare" {
		probes = nil
		for _, level := range []string{"high", "max"} {
			if len(t.levels) == 0 || slices.Contains(t.levels, level) {
				probes = append(probes, level)
			}
		}
		probes = append(probes, "codex_direct", "codex_update")
		if !t.oauth {
			probes = append(probes, "api_persistent")
		}
	}
	success, stop := true, false
	for _, item := range probes {
		if err := c.Request.Context().Err(); err != nil {
			return err
		}
		r := reasoningProbeResult{Probe: item, Model: t.model, Status: "skipped"}
		if !stop {
			s.runReasoningProbe(c, t, &r)
			for _, v := range []*string{&r.Returned, &r.Effort, &r.Detail} {
				if *v != "" {
					*v = truncateString(redactAccountTestError(c, sanitizeOpenAIPassthroughClientErrorText(a, *v)), 512)
				}
			}
			switch r.Status {
			case "ok", "confirmed", "unconfirmed":
			case "rejected":
				success = false
			default:
				stop = true
				success = false
			}
		}
		if err := emit(TestEvent{Type: "reasoning_probe_result", Data: r}); err != nil {
			return err
		}
	}
	return emit(TestEvent{Type: "test_complete", Success: success})
}

func (s *AccountTestService) runReasoningProbe(c *gin.Context, t reasoningProbeTarget, r *reasoningProbeResult) {
	payload, sent := t.payload(r.Probe)
	if payload == nil {
		r.Status = "unknown"
		r.Detail = "测试请求缺少对话内容，未向上游发送。请检查测试模板后重试。"
		return
	}
	r.Sent = sent
	r.Status = "network"
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	ctx := WithHTTPUpstreamProfile(c.Request.Context(), HTTPUpstreamProfileOpenAI)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.url, bytes.NewReader(raw))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+t.token)
	if t.chat {
		req.Header.Set("Accept", "text/event-stream")
		applyChatTestHeaders(c, req, t.account, t.url, raw)
	} else {
		if !t.oauth {
			applyOpenAICodexProbeHeaders(req.Header)
		}
		applyResponsesTestHeaders(req, t.credential, t.oauth)
	}
	if ctx.Err() != nil {
		return
	}
	resp, err := s.doOpenAIAccountTestUpstream(req, t.proxy, t.account, true)
	if err != nil {
		if e, ok := err.(interface{ Timeout() bool }); ok && e.Timeout() {
			r.Status = "timeout"
		}
		return
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 32768))
		r.failure(resp.StatusCode, gjson.ParseBytes(data))
		return
	}
	r.readStream(resp.Body, t.chat)
}

func (r *reasoningProbeResult) failure(status int, data gjson.Result) {
	r.Status = "unknown"
	r.Detail = firstNonEmpty(data.Get("error.message").Str, data.Get("response.error.message").Str, data.Get("message").Str)
	if status == 0 {
		switch semantic := openAIStreamFailedEventSemanticStatus([]byte(data.Raw), r.Detail); semantic {
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests:
			status = semantic
		}
	}
	switch status {
	case 401, 403:
		r.Status = "auth"
		return
	case 429:
		r.Status = "limited"
		return
	case 0, 400, 422:
	default:
		return
	}
	text := strings.ToLower(r.Detail + " " + data.Get("response.error.param").Str + " " + data.Get("error.param").Str + " " + data.Get("param").Str)
	if (strings.Contains(text, "reasoning.effort") || strings.Contains(text, "reasoning_effort") || r.Probe == "api_persistent" && strings.Contains(text, "persistent") || r.Probe == "codex_update" && strings.Contains(text, "configuration_update")) &&
		(strings.Contains(text, "invalid") || strings.Contains(text, "unsupported") || strings.Contains(text, "not supported") || strings.Contains(text, "does not support") || strings.Contains(text, "unknown parameter") || strings.Contains(text, "不支持")) {
		r.Status = "rejected"
	}
}

// Stream text proves output only. Never interpret text, clock calls, or the
// echoed input configuration as evidence of an active persistent deadline.
func (r *reasoningProbeResult) readStream(body io.Reader, chat bool) {
	r.Status = "interrupted"
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 4096), 4<<20)
	output, done, finished := false, false, false
	deadline := ""
	inspect := func(item gjson.Result) {
		switch item.Get("type").Str {
		case "reasoning_deadline":
			cutoff := item.Get("deadline").Str
			when, err := time.Parse(time.RFC3339, cutoff)
			if err == nil && strings.HasSuffix(cutoff, "Z") && when.After(time.Now()) {
				deadline = cutoff
			}
		case "message":
			item.Get("content").ForEach(func(_, part gjson.Result) bool {
				if part.Get("type").Str == "output_text" && strings.TrimSpace(part.Get("text").Str) != "" {
					output = true
				}
				return true
			})
		}
	}
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		raw := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if raw == "[DONE]" {
			done = chat && finished
			break
		}
		if !gjson.Valid(raw) {
			return
		}
		event := gjson.Parse(raw)
		kind := event.Get("type").Str
		if kind == "error" || kind == "response.failed" || kind == "response.incomplete" || event.Get("error").IsObject() || event.Get("response.error").IsObject() {
			r.failure(0, event)
			return
		}
		model := firstNonEmpty(event.Get("response.model").Str, event.Get("model").Str)
		if model != "" {
			r.Returned = model
			if !upstreamModelsMatchForAudit(r.Model, model) {
				r.Status = "mismatch"
				return
			}
		}
		if chat {
			if strings.TrimSpace(event.Get("choices.0.delta.content").Str) != "" {
				output = true
			}
			if event.Get("choices.0.finish_reason").Str == "stop" {
				finished = true
			}
			r.Effort = firstNonEmpty(event.Get("reasoning_effort").Str, r.Effort)
			continue
		}
		switch kind {
		case "response.output_text.delta":
			if strings.TrimSpace(event.Get("delta").Str) != "" {
				output = true
			}
		case "response.output_item.done":
			inspect(event.Get("item"))
		case "response.completed":
			if status := event.Get("response.status").Str; status != "" && status != "completed" {
				return
			}
			event.Get("response.output").ForEach(func(_, item gjson.Result) bool { inspect(item); return true })
			r.Effort = event.Get("response.reasoning.effort").Str
			done = true
		}
		if done {
			break
		}
	}
	if err := scanner.Err(); err != nil {
		if e, ok := err.(interface{ Timeout() bool }); ok && e.Timeout() {
			r.Status = "timeout"
		}
		return
	}
	if !done || !output {
		return
	}
	r.Status = "ok"
	switch r.Probe {
	case "codex_direct", "codex_update", "api_persistent":
		r.Status = "unconfirmed"
		if deadline != "" && r.Returned != "" {
			r.Status = "confirmed"
			r.Deadline = deadline
		}
	}
}
