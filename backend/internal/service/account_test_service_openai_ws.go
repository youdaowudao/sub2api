package service

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
)

const (
	responsesWSAccountTestTimeout = 90 * time.Second
	// Kept apart from openai.DefaultTestModel, which billing also falls back to.
	responsesWSAccountTestDefaultModel = "gpt-6.2-sol"
)

// testOpenAIResponsesWSConnection deliberately dials the selected upstream
// directly. A successful test must never result from production HTTP fallback,
// a pooled connection, or a synthetic account response.
func (s *AccountTestService) testOpenAIResponsesWSConnection(c *gin.Context, account *Account, modelID string) error {
	gateway := s.openaiGatewayService
	if gateway == nil {
		return s.sendErrorAndEnd(c, "WS 测试服务不可用")
	}
	if !account.IsOpenAI() || (!account.IsOpenAIApiKey() && !account.IsOpenAIOAuthLike()) ||
		!account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatCompletions) || account.IsSyntheticUITest() ||
		(gateway.pluginManager != nil && gateway.pluginManager.ShouldRouteOpenAIOAuth(account)) {
		return s.sendErrorAndEnd(c, "此账号不支持普通 OpenAI WS 接口测试")
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), responsesWSAccountTestTimeout)
	defer cancel()
	credentialAccount, err := resolveCredentialAccount(ctx, s.accountRepo, account)
	if err != nil {
		return s.sendAccountTestCredentialError(c, err, "无法读取账号认证配置")
	}

	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		modelID = responsesWSAccountTestDefaultModel
	}
	model := strings.TrimSpace(resolveOpenAIAccountTestModel(c, account, modelID))
	if credentialAccount.IsOpenAIOAuthLike() {
		model = normalizeOpenAIModelForUpstream(credentialAccount, model)
	}
	if model == "" {
		return s.sendErrorAndEnd(c, "测试模型为空，请检查账号模型映射")
	}

	// The usual account-test stream, not an upgrade of the admin HTTP request.
	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("X-Accel-Buffering", "no")
	c.Writer.Flush()
	s.sendEvent(c, TestEvent{Type: "test_start", Model: model})

	var token string
	if credentialAccount.IsOpenAIApiKey() {
		token = credentialAccount.GetOpenAIProtocolAPIKey()
	} else if !credentialAccount.IsOpenAIAgentIdentity() {
		token = credentialAccount.GetOpenAIAccessToken()
	}
	if err := validateOpenAIWSBearerToken(credentialAccount, token); err != nil {
		return s.sendErrorAndEnd(c, "账号没有可用的认证凭据")
	}

	wsURL, err := gateway.buildOpenAIResponsesWSURL(account)
	// The configured URL can include a secret query parameter. Keep it, and
	// the actual outgoing authorization/override values, out of test errors.
	secrets := []string{account.GetOpenAIBaseURL(), wsURL}
	for _, raw := range append([]string(nil), secrets...) {
		if u, e := url.Parse(raw); e == nil {
			for _, vals := range u.Query() {
				secrets = append(secrets, vals...)
			}
			if u.User != nil {
				password, _ := u.User.Password()
				secrets = append(secrets, u.User.Username(), password)
			}
		}
	}
	redact := func(message string) string {
		message = redactAccountTestErrorWithSecrets(c, message, credentialAccount, secrets)
		message = string(redactAgentIdentitySensitiveBodyForAccount(ctx, s.accountRepo, credentialAccount, []byte(message)))
		return redactContentModerationSecrets(message)
	}
	var generation *responsesWSProbeGeneration
	var generationStart time.Time
	finishGeneration := func() {
		if generation != nil {
			generation.ElapsedMS = time.Since(generationStart).Milliseconds()
			// Later events (including the terminal error) can identify sensitive
			// values that were previously present in a text observation.
			generation.ReportedModel = redact(generation.ReportedModel)
			generation.CloseReason = redact(generation.CloseReason)
			if generation.CodexRateLimits != nil {
				generation.CodexRateLimits.MeteredLimit = redact(generation.CodexRateLimits.MeteredLimit)
			}
			s.sendEvent(c, TestEvent{Type: "ws_probe_generation", Data: generation})
		}
	}
	unknown := func(message string) error {
		finishGeneration()
		safe := redact("测试未确认：" + message)
		s.sendEvent(c, TestEvent{Type: "content", Text: safe + "\n"})
		return errors.New(safe)
	}
	failure := func(message string, cause error) error {
		if ctx.Err() != nil || isResponsesWSProbeTimeout(cause) {
			// The shared text probe returns unknown at EOF without an error or
			// successful terminal event. A timeout is not evidence of failure.
			return unknown(message)
		}
		finishGeneration()
		return s.sendErrorAndEnd(c, redact(message))
	}
	if err != nil {
		return failure("WS 连接未建立：上游地址无效", err)
	}

	session := uuid.NewString()
	probeRequest := (&http.Request{Header: make(http.Header)}).WithContext(ctx)
	probeRequest.Header.Set("User-Agent", CodexCanonicalUserAgent())
	probeRequest.Header.Set("session-id", session)
	probeContext := &gin.Context{Request: probeRequest}
	probeContext.Set(codexAccountIdentitySourceContextKey, credentialAccount)
	headers, _, err := gateway.buildOpenAIWSHeaders(ctx, probeContext, account, token,
		OpenAIWSProtocolDecision{Transport: OpenAIUpstreamTransportResponsesWebsocketV2}, true,
		"", "", session, model, "")
	if err != nil {
		return failure("WS 连接未建立：无法构造上游请求头", err)
	}
	if credentialAccount.IsOpenAIAgentIdentity() {
		// A connectivity probe must not register/refresh a task or invalidate
		// live session credentials.
		if strings.TrimSpace(credentialAccount.GetCredential("task_id")) == "" {
			return unknown("账号身份尚未准备完成")
		}
		secrets = append(secrets, credentialAccount.GetCredential("task_id"), credentialAccount.GetCredential("agent_runtime_id"))
		auth, err := buildAgentIdentityAuthenticationHeaders(ctx, s.accountRepo, s.agentIdentityWS, &s.agentIdentityTaskMu, credentialAccount)
		if err != nil {
			return failure("WS 连接未建立：无法构造账号身份认证", err)
		}
		headers.Set("Authorization", auth.Get("Authorization"))
	}
	for _, value := range headers.Values("Authorization") {
		secrets = append(secrets, value)
		if _, credential, ok := strings.Cut(value, " "); ok {
			secrets = append(secrets, strings.TrimSpace(credential))
		}
	}
	for name := range account.GetHeaderOverrides() {
		for actual, values := range headers {
			if strings.EqualFold(name, actual) {
				secrets = append(secrets, values...)
			}
		}
	}

	proxyURL := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}
	dialer := s.responsesWSDialer
	if dialer == nil {
		dialer = newDefaultOpenAIWSClientDialer()
		if privateDialer, ok := dialer.(*coderOpenAIWSClientDialer); ok {
			defer func() {
				for _, entry := range privateDialer.proxyClients {
					closeOpenAIWSProxyClient(entry.client)
				}
			}()
		}
	}
	dialCtx, cancelDial := context.WithTimeout(ctx, gateway.openAIWSDialTimeout())
	dialStarted := time.Now()
	conn, status, handshakeHeaders, dialErr := dialer.Dial(dialCtx, wsURL, headers, proxyURL)
	dialElapsed := time.Since(dialStarted).Milliseconds()
	cancelDial()
	// Sensitive handshake state can also be echoed by a provider in its error
	// or close reason. Include it only in the existing error redaction scope.
	secrets = appendResponsesWSProbeHeaderSecrets(secrets, handshakeHeaders)
	handshakeInfo := newResponsesWSProbeHandshake(dialErr == nil && conn != nil, status, handshakeHeaders, redact)
	handshakeInfo.ElapsedMS = dialElapsed
	s.sendEvent(c, TestEvent{Type: "ws_probe_handshake", Data: handshakeInfo})
	if dialErr != nil {
		detail := dialErr.Error()
		var handshake *openAIWSHandshakeError
		if errors.As(dialErr, &handshake) && len(handshake.Body) > 0 {
			if credentialAccount.IsOpenAIAgentIdentity() && isAgentIdentityTaskInvalidHTTPResponse(status, handshake.Body) {
				return unknown("账号身份已失效，请检查账号认证后重试")
			}
			if reason := responsesWSProbeHandshakeReason(handshake.Body); reason != "" {
				detail += ": " + reason
			}
		}
		prefix := "WS 连接未建立"
		if status > 0 {
			prefix += fmt.Sprintf(" (HTTP %d)", status)
		}
		return failure(prefix+"："+detail, dialErr)
	}
	if conn == nil {
		return failure("WS 连接未建立：上游未返回连接", nil)
	}
	defer func() {
		// This is a disposable connection. Do not keep it in the pool or
		// extend the request deadline waiting on an unresponsive close peer.
		if closer, ok := conn.(openAIWSForceCloser); ok {
			_ = closer.CloseNow()
		} else {
			_ = conn.Close()
		}
	}()
	s.sendEvent(c, TestEvent{Type: "content", Text: "WS 握手成功\n"})

	payload := createOpenAITestPayload(model, credentialAccount.IsOpenAIOAuthLike())
	payload["instructions"] = "Reply briefly."
	payload["store"] = false
	payload = gateway.buildOpenAIWSCreatePayload(payload, account)
	generation = &responsesWSProbeGeneration{}
	generationStart = time.Now()
	writeCtx, cancelWrite := context.WithTimeout(ctx, gateway.openAIWSWriteTimeout())
	writeErr := conn.WriteJSON(writeCtx, payload)
	cancelWrite()
	if writeErr != nil {
		generation.observeClose(writeErr, redact)
		return failure("WS 已连接，生成未通过："+writeErr.Error(), writeErr)
	}

	for {
		readCtx, cancelRead := context.WithTimeout(ctx, gateway.openAIWSReadTimeout())
		message, readErr := conn.ReadMessage(readCtx)
		cancelRead()
		if readErr != nil {
			generation.observeClose(readErr, redact)
			if status := coderws.CloseStatus(readErr); status != -1 && status != coderws.StatusNormalClosure && status != coderws.StatusGoingAway {
				return failure("WS 已连接，生成未通过："+readErr.Error(), readErr)
			}
			// No completed event is an unknown result, even after a normal
			// close. Preserve the successful handshake in the existing SSE.
			return unknown("未收到 WS 完成响应：" + readErr.Error())
		}
		if !gjson.ValidBytes(message) {
			return failure("WS 已连接，生成未通过：上游返回的 WS 事件不是有效 JSON", nil)
		}
		eventType := gjson.GetBytes(message, "type").String()
		switch eventType {
		case "codex.response.metadata":
			metadataHeaders := responsesWSProbeEventHeaders(gjson.GetBytes(message, "headers"))
			secrets = appendResponsesWSProbeHeaderSecrets(secrets, metadataHeaders)
			if rates := parseResponsesWSProbeRateLimits(metadataHeaders); rates != nil {
				generation.MetadataRateLimits = rates
			}
		case "codex.rate_limits":
			if rates := parseResponsesWSProbeCodexEvent(message, redact); rates != nil {
				generation.CodexRateLimits = rates
			}
		case "response.created", "response.in_progress", "response.completed", "response.done", "response.failed", "response.incomplete", "response.cancelled", "response.canceled":
			if reported := gjson.GetBytes(message, "response.model"); reported.Type == gjson.String {
				generation.ReportedModel = redact(reported.Str)
			}
		}
		switch eventType {
		case "response.completed", "response.done":
			if usage, ok := extractOpenAIUsageFromValidJSONBytes(message); ok {
				generation.Usage = &usage
			}
			response := gjson.GetBytes(message, "response")
			id := response.Get("id")
			status := response.Get("status")
			if id.Type == gjson.String && strings.TrimSpace(id.String()) != "" &&
				(status.String() == "completed" || (eventType == "response.completed" && !status.Exists())) {
				finishGeneration()
				return s.completeAccountTest(c)
			}
			return unknown("上游完成事件缺少有效响应 ID 或完成状态")
		case "error", "response.failed", "response.incomplete", "response.cancelled", "response.canceled":
			var errorRates *responsesWSProbeRateLimits
			for _, path := range []string{"response.error.headers", "error.headers", "headers"} {
				errorHeaders := responsesWSProbeEventHeaders(gjson.GetBytes(message, path))
				secrets = appendResponsesWSProbeHeaderSecrets(secrets, errorHeaders)
				if errorRates == nil {
					errorRates = parseResponsesWSProbeRateLimits(errorHeaders)
				}
			}
			if errorRates != nil {
				generation.MetadataRateLimits = errorRates
			}
			if usage, ok := extractOpenAIUsageFromValidJSONBytes(message); ok {
				generation.Usage = &usage
			}
			if credentialAccount.IsOpenAIAgentIdentity() && isAgentIdentityTaskInvalidHTTPResponse(http.StatusUnauthorized, message) {
				return unknown("账号身份已失效，请检查账号认证后重试")
			}
			detail := responsesWSProbeEventErrorReason(message)
			if detail == "" {
				detail = "上游未正常完成生成"
			}
			return failure("WS 已连接，生成未通过："+detail, nil)
		}
	}
}

func isResponsesWSProbeTimeout(err error) bool {
	var netErr net.Error
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
		(errors.As(err, &netErr) && netErr.Timeout())
}
