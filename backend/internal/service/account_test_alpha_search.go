package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
)

// testOpenAIAlphaSearchConnection performs exactly one fixed-account search
// using the same model mapping, request builder and transport as the gateway.
// It deliberately does not call ForwardAlphaSearch: that path owns production
// usage, failover, account-state effects and the client's HTTP response.
func (s *AccountTestService) testOpenAIAlphaSearchConnection(c *gin.Context, account *Account, modelID, prompt string) error {
	modelID, prompt = strings.TrimSpace(modelID), strings.TrimSpace(prompt)
	if modelID == "" || prompt == "" {
		return s.sendErrorAndEnd(c, "请填写模型和搜索关键词")
	}
	gateway := s.openaiGatewayService
	if gateway == nil || gateway.httpUpstream == nil {
		return s.sendErrorAndEnd(c, "搜索测试服务不可用，请稍后重试")
	}
	ctx := WithHTTPUpstreamRedirectsDisabled(c.Request.Context())
	if ctx.Err() != nil {
		return s.sendErrorAndEnd(c, "搜索测试已取消，可以重新测试")
	}
	upstreamModel := resolveOpenAIAlphaSearchUpstreamModel(account, modelID)
	if strings.TrimSpace(upstreamModel) == "" {
		return s.sendErrorAndEnd(c, "无法取得映射后模型，请检查账号模型设置")
	}
	token, _, err := gateway.GetAccessToken(ctx, account)
	if err != nil {
		return s.sendErrorAndEnd(c, "无法取得账号凭据，请检查已保存的账号配置")
	}
	payload, err := json.Marshal(map[string]any{
		"id":       uuid.NewString(),
		"model":    upstreamModel,
		"commands": map[string]any{"search_query": []map[string]string{{"q": prompt}}},
		"settings": map[string]any{"allowed_callers": []string{"direct"}, "external_web_access": true},
	})
	if err != nil {
		return s.sendErrorAndEnd(c, "无法构造搜索测试请求，请检查输入后重试")
	}
	payload, err = sanitizeOpenAIAlphaSearchBody(payload)
	if err != nil {
		return s.sendErrorAndEnd(c, "无法构造搜索测试请求，请检查输入后重试")
	}
	// No real user/group or inbound gateway headers are supplied to this probe.
	req, err := gateway.buildOpenAIAlphaSearchRequest(ctx, nil, account, payload, token)
	if err != nil {
		return s.sendErrorAndEnd(c, "无法构造上游搜索请求，请检查已保存的上游地址及请求配置")
	}
	proxyURL := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}
	s.sendEvent(c, TestEvent{Type: "test_start", Model: upstreamModel})
	resp, err := gateway.doOpenAIUpstream(req, proxyURL, account)
	if err != nil {
		return s.sendErrorAndEnd(c, alphaSearchTestRequestError(ctx, err))
	}
	if resp == nil {
		return s.sendErrorAndEnd(c, "未收到上游搜索响应，请检查网络和上游后重试")
	}
	if resp.Body != nil {
		defer func() { _ = resp.Body.Close() }()
	}
	code := resp.StatusCode
	s.sendEvent(c, TestEvent{Type: "status", Text: fmt.Sprintf("上游 HTTP %d", code)})
	if code >= http.StatusMultipleChoices && code < http.StatusBadRequest {
		s.sendEvent(c, TestEvent{Type: "status", Text: "测试不跟随重定向，生产会按现有规则跟随"})
	}
	body, err := readUpstreamResponseBodyLimited(resp.Body, resolveUpstreamResponseReadLimit(gateway.cfg))
	if err != nil {
		if errors.Is(err, ErrUpstreamResponseBodyTooLarge) {
			return s.sendErrorAndEnd(c, "上游搜索响应超过读取上限，无法确认结果")
		}
		if ctx.Err() != nil {
			return s.sendErrorAndEnd(c, alphaSearchTestRequestError(ctx, err))
		}
		return s.sendErrorAndEnd(c, "无法完整读取上游搜索响应，可以重新测试")
	}
	if ctx.Err() != nil {
		return s.sendErrorAndEnd(c, alphaSearchTestRequestError(ctx, ctx.Err()))
	}
	hasResult := code >= http.StatusOK && code < http.StatusMultipleChoices && alphaSearchTestHasResult(body)
	if summary := alphaSearchTestSummary(account, req, token, body); summary != "" {
		s.sendEvent(c, TestEvent{Type: "status", Text: "上游提示：" + summary})
	} else if !hasResult {
		s.sendEvent(c, TestEvent{Type: "status", Text: "上游未提供可安全展示的提示"})
	}
	if code < http.StatusOK || code >= http.StatusMultipleChoices {
		return s.sendErrorAndEnd(c, fmt.Sprintf("本次上游返回 HTTP %d，搜索测试未成功；请检查上游或稍后复测", code))
	}
	if !hasResult {
		return s.sendErrorAndEnd(c, "接口已响应，但无法确认有效搜索结果")
	}
	s.sendEvent(c, TestEvent{Type: "status", Text: "本次返回可识别搜索结果"})
	s.sendEvent(c, TestEvent{Type: "test_complete", Success: true})
	return nil
}

func alphaSearchTestRequestError(ctx context.Context, err error) string {
	if errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled) {
		return "搜索测试已取消，可以重新测试"
	}
	var networkErr net.Error
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) ||
		(errors.As(err, &networkErr) && networkErr.Timeout()) {
		return "请求上游搜索超时，可以稍后重试"
	}
	// Transport errors may contain URLs, headers or credentials. Report the
	// failed step without interpolating an unrestricted upstream error.
	return "请求上游搜索失败，未收到完整响应，请检查网络或上游后重试"
}

func alphaSearchTestHasResult(body []byte) bool {
	if !json.Valid(body) {
		return false
	}
	root := gjson.ParseBytes(body)
	if !root.IsObject() {
		return false
	}
	if problem := root.Get("error"); problem.Exists() && problem.Type != gjson.Null {
		switch problem.Type {
		case gjson.String:
			if strings.TrimSpace(problem.String()) != "" {
				return false
			}
		case gjson.JSON:
			if len(problem.Map()) > 0 || len(problem.Array()) > 0 {
				return false
			}
		default:
			return false
		}
	}
	if root.Get("type").String() == "error" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(root.Get("status").String())) {
	case "failed", "failure", "error", "incomplete", "cancelled", "canceled":
		return false
	}
	if out := root.Get("output"); out.Type == gjson.String && strings.TrimSpace(out.String()) != "" {
		return true
	}
	results := root.Get("results")
	if !results.IsArray() {
		return false
	}
	for _, result := range results.Array() {
		if result.IsObject() && result.Get("type").String() == "text_result" {
			if url := result.Get("url"); url.Type == gjson.String && strings.TrimSpace(url.String()) != "" {
				return true
			}
		}
	}
	return false
}

// alphaSearchTestSummary only returns bounded, redacted structured messages.
// Never fall back to the response body or a transport's raw error.
func alphaSearchTestSummary(account *Account, req *http.Request, token string, body []byte) string {
	if !json.Valid(body) {
		return ""
	}
	message := strings.TrimSpace(extractUpstreamErrorMessage(body))
	if message == "" || !utf8.ValidString(message) || json.Valid([]byte(message)) {
		// Structured objects/arrays (including unexpected error shapes) are
		// not a safe textual summary.
		return ""
	}
	secrets := []string{token, account.GetCredential("api_key"), account.GetCredential("access_token"), account.GetCredential("refresh_token"), account.GetCredential("id_token"), account.GetCredential("password"), account.GetCredential("client_secret"), account.GetCredential("secret")}
	if account.Proxy != nil {
		secrets = append(secrets, account.Proxy.URL(), account.Proxy.Username, account.Proxy.Password, account.Proxy.Host)
	}
	// Custom headers may contain credentials of arbitrary length or format.
	// Omit the entire known value even when it is too short for pattern filters.
	for _, values := range req.Header {
		secrets = append(secrets, values...)
	}
	// Also recognize URL-encoded echoes. Match longest first to avoid
	// leaving the suffix of an overlapping credential visible.
	for _, value := range append([]string(nil), secrets...) {
		if value != "" {
			secrets = append(secrets, url.QueryEscape(value), url.PathEscape(value))
		}
	}
	sort.Slice(secrets, func(i, j int) bool { return len(secrets[i]) > len(secrets[j]) })
	replacements := make([]string, 0, len(secrets)*2)
	for _, value := range secrets {
		if value != "" {
			replacements = append(replacements, value, "[redacted]")
		}
	}
	message = strings.NewReplacer(replacements...).Replace(message)
	message = sanitizeOpenAIPassthroughClientErrorText(account, message)
	message = redactContentModerationSecrets(message)
	message = strings.Join(strings.Fields(message), " ")
	if !utf8.ValidString(message) {
		return ""
	}
	const maxSummaryBytes = 2048 // same bound as quick account-test errors
	if len(message) > maxSummaryBytes {
		message = message[:maxSummaryBytes]
		for !utf8.ValidString(message) {
			message = message[:len(message)-1]
		}
	}
	return message
}
