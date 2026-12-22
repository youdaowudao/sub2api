package service

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/xai"
	coderws "github.com/coder/websocket"
	"github.com/tidwall/gjson"
)

// These are observations from the disposable admin probe, not account capability
// settings. Never attach the original handshake headers or event payload.
type responsesWSProbeHandshake struct {
	Connected       bool                        `json:"connected"`
	HTTPStatus      int                         `json:"http_status,omitempty"`
	ElapsedMS       int64                       `json:"elapsed_ms"`
	MaxMessageBytes *int64                      `json:"max_message_bytes,omitempty"`
	Compression     string                      `json:"compression,omitempty"`
	Subprotocol     string                      `json:"subprotocol,omitempty"`
	RequestID       string                      `json:"request_id,omitempty"`
	RateLimits      *responsesWSProbeRateLimits `json:"rate_limits,omitempty"`
}

type responsesWSProbeGeneration struct {
	ElapsedMS          int64                       `json:"elapsed_ms"`
	CloseCode          int                         `json:"close_code,omitempty"`
	CloseReason        string                      `json:"close_reason,omitempty"`
	ReportedModel      string                      `json:"reported_model,omitempty"`
	Usage              *OpenAIUsage                `json:"usage,omitempty"`
	MetadataRateLimits *responsesWSProbeRateLimits `json:"metadata_rate_limits,omitempty"`
	CodexRateLimits    *responsesWSProbeRateLimits `json:"codex_rate_limits,omitempty"`
}

type responsesWSProbeRateLimits struct {
	Codex             *OpenAICodexUsageSnapshot `json:"codex,omitempty"`
	PrimaryResetAt    *int64                    `json:"primary_reset_at,omitempty"`
	SecondaryResetAt  *int64                    `json:"secondary_reset_at,omitempty"`
	Requests          *xai.QuotaWindow          `json:"requests,omitempty"`
	Tokens            *xai.QuotaWindow          `json:"tokens,omitempty"`
	RetryAfterSeconds *int                      `json:"retry_after_seconds,omitempty"`
	RetryAfterMS      *int64                    `json:"retry_after_ms,omitempty"`
	HasCredits        *bool                     `json:"has_credits,omitempty"`
	UnlimitedCredits  *bool                     `json:"unlimited_credits,omitempty"`
	CreditBalance     *float64                  `json:"credit_balance,omitempty"`
	MeteredLimit      string                    `json:"metered_limit,omitempty"`
}

func newResponsesWSProbeHandshake(connected bool, status int, headers http.Header, redact func(string) string) responsesWSProbeHandshake {
	info := responsesWSProbeHandshake{Connected: connected, HTTPStatus: status, RateLimits: parseResponsesWSProbeRateLimits(headers)}
	// These are known tracing headers, including the two relay conventions.
	// Do not inspect arbitrary configured header names, which can name secrets.
	for _, name := range []string{"x-request-id", sub2APIRequestIDHeader, newAPIRequestIDHeader, "request-id"} {
		if id, _ := upstreamRequestIDValue(headers, name); id != "" {
			safe := redact(id)
			if safe != id {
				info.RequestID = "[redacted]"
			} else {
				info.RequestID = maskOpaqueIdentity(safe)
			}
			break
		}
	}
	if !connected {
		return info
	}
	if limit, ok := parseOpenAIWSMaxMessageBytes(headers); ok {
		info.MaxMessageBytes = &limit
	}
	for _, value := range headers.Values("Sec-WebSocket-Extensions") {
		for _, extension := range strings.Split(value, ",") {
			parts := strings.Split(extension, ";")
			if strings.EqualFold(strings.TrimSpace(parts[0]), "permessage-deflate") {
				info.Compression = "permessage-deflate"
				for _, param := range parts[1:] {
					switch strings.ToLower(strings.TrimSpace(param)) {
					case "client_no_context_takeover", "server_no_context_takeover":
						info.Compression += "; " + strings.ToLower(strings.TrimSpace(param))
					}
				}
			}
		}
	}
	info.Subprotocol = redact(strings.TrimSpace(headers.Get("Sec-WebSocket-Protocol")))
	return info
}

func parseResponsesWSProbeRateLimits(headers http.Header) *responsesWSProbeRateLimits {
	info := &responsesWSProbeRateLimits{Codex: ParseCodexRateLimitHeaders(headers)}
	if info.Codex != nil {
		// ParseFloat accepts NaN/Inf. Omit malformed observations individually
		// so json.Marshal cannot discard the other handshake facts.
		for _, field := range []**float64{&info.Codex.PrimaryUsedPercent, &info.Codex.SecondaryUsedPercent, &info.Codex.PrimaryOverSecondaryPercent} {
			if *field != nil && (math.IsNaN(**field) || math.IsInf(**field, 0) || **field < 0) {
				*field = nil
			}
		}
		for _, field := range []**int{&info.Codex.PrimaryResetAfterSeconds, &info.Codex.PrimaryWindowMinutes, &info.Codex.SecondaryResetAfterSeconds, &info.Codex.SecondaryWindowMinutes} {
			if *field != nil && **field < 0 {
				*field = nil
			}
		}
		info.Codex.UpdatedAt = "" // The enclosing probe already says when this was observed.
		if *info.Codex == (OpenAICodexUsageSnapshot{}) {
			info.Codex = nil
		}
	}
	// The shared quota parser supports the ordinary OpenAI-compatible header
	// family. Copy only its parsed numeric windows, never its raw Headers map.
	if quota := xai.ParseQuotaHeaders(headers, 0); quota != nil {
		info.Requests, info.Tokens = quota.Requests, quota.Tokens
		for _, window := range []*xai.QuotaWindow{info.Requests, info.Tokens} {
			if window == nil {
				continue
			}
			if window.Limit != nil && *window.Limit < 0 {
				window.Limit = nil
			}
			if window.Remaining != nil && *window.Remaining < 0 {
				window.Remaining = nil
			}
			if _, err := time.Parse(time.RFC3339, window.ResetAt); err != nil {
				window.ResetUnix, window.ResetAt = nil, ""
			}
		}
		if info.Requests != nil && *info.Requests == (xai.QuotaWindow{}) {
			info.Requests = nil
		}
		if info.Tokens != nil && *info.Tokens == (xai.QuotaWindow{}) {
			info.Tokens = nil
		}
		if quota.RetryAfterSeconds != nil && *quota.RetryAfterSeconds >= 0 {
			info.RetryAfterSeconds = quota.RetryAfterSeconds
		}
	}
	info.PrimaryResetAt = responsesWSProbeResetAt(headers.Get("x-codex-primary-reset-at"))
	info.SecondaryResetAt = responsesWSProbeResetAt(headers.Get("x-codex-secondary-reset-at"))
	if ms, err := strconv.ParseInt(headers.Get("retry-after-ms"), 10, 64); err == nil && ms >= 0 {
		info.RetryAfterMS = &ms
	}
	info.HasCredits = responsesWSProbeBool(headers.Get("x-codex-credits-has-credits"))
	info.UnlimitedCredits = responsesWSProbeBool(headers.Get("x-codex-credits-unlimited"))
	if value, err := strconv.ParseFloat(headers.Get("x-codex-credits-balance"), 64); err == nil && !math.IsNaN(value) && !math.IsInf(value, 0) {
		info.CreditBalance = &value
	}
	if *info == (responsesWSProbeRateLimits{}) {
		return nil
	}
	return info
}

func responsesWSProbeResetAt(raw string) *int64 {
	value, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || value <= 0 {
		return nil
	}
	if year := time.Unix(value, 0).Year(); year < 1970 || year > 9999 {
		return nil
	}
	return &value
}

func responsesWSProbeBool(raw string) *bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "1":
		value := true
		return &value
	case "false", "0":
		value := false
		return &value
	default:
		return nil
	}
}

// Codex's rate_limits event reports per-meter windows and credits. Feed the
// same typed parser as handshake observations to keep the meanings aligned.
func parseResponsesWSProbeCodexEvent(message []byte, redact func(string) string) *responsesWSProbeRateLimits {
	headers := make(http.Header)
	for _, window := range []string{"primary", "secondary"} {
		for _, field := range []string{"used_percent", "window_minutes", "reset_at"} {
			value := gjson.GetBytes(message, "rate_limits."+window+"."+field)
			if value.Type == gjson.Number {
				headers.Set("x-codex-"+window+"-"+strings.ReplaceAll(field, "_", "-"), value.Raw)
			}
		}
	}
	for _, field := range []string{"has_credits", "unlimited", "balance"} {
		value := gjson.GetBytes(message, "credits."+field)
		if value.Type == gjson.True || value.Type == gjson.False || value.Type == gjson.String || value.Type == gjson.Number {
			headers.Set("x-codex-credits-"+strings.ReplaceAll(field, "_", "-"), value.String())
		}
	}
	info := parseResponsesWSProbeRateLimits(headers)
	if info != nil {
		meter := gjson.GetBytes(message, "metered_limit_name")
		if meter.Type != gjson.String {
			meter = gjson.GetBytes(message, "limit_name")
		}
		if meter.Type == gjson.String {
			info.MeteredLimit = redact(meter.Str)
		}
	}
	return info
}

// Headers that can accompany a metadata event or be echoed in a later error.
// Sensitive values are only used by the probe's existing redaction scope.
func responsesWSProbeSensitiveHeader(name string) bool {
	switch strings.ToLower(name) {
	case "authorization", "proxy-authorization", "cookie", "set-cookie", "x-codex-turn-state", "x-codex-turn-metadata", "x-api-key":
		return true
	default:
		return false
	}
}

func appendResponsesWSProbeHeaderSecrets(secrets []string, headers http.Header) []string {
	for name, values := range headers {
		if !responsesWSProbeSensitiveHeader(name) {
			continue
		}
		for _, value := range values {
			secrets = appendResponseWSProbeSecret(secrets, value)
			if strings.EqualFold(name, "Authorization") || strings.EqualFold(name, "Proxy-Authorization") {
				if _, credential, ok := strings.Cut(value, " "); ok {
					secrets = appendResponseWSProbeSecret(secrets, strings.TrimSpace(credential))
				}
			}
		}
	}
	for _, cookie := range (&http.Response{Header: headers}).Cookies() {
		secrets = appendResponseWSProbeSecret(secrets, cookie.Value)
	}
	for _, cookie := range (&http.Request{Header: headers}).Cookies() {
		secrets = appendResponseWSProbeSecret(secrets, cookie.Value)
	}
	return secrets
}

func appendResponseWSProbeSecret(secrets []string, value string) []string {
	if value == "" {
		return secrets
	}
	for _, previous := range secrets {
		if value == previous {
			return secrets
		}
	}
	return append(secrets, value)
}

// Accept the scalar values used by Codex and array values already supported by
// the gateway's metadata header handling. Conflicting numeric values are not
// unambiguous observations. Sensitive values are collected for redaction only.
func responsesWSProbeEventHeaders(fields gjson.Result) http.Header {
	headers := make(http.Header)
	if !fields.IsObject() {
		return headers
	}
	fields.ForEach(func(key, value gjson.Result) bool {
		name := strings.ToLower(key.Str)
		if !responsesWSProbeSensitiveHeader(name) && !strings.HasPrefix(name, "x-codex-primary-") && !strings.HasPrefix(name, "x-codex-secondary-") && !strings.HasPrefix(name, "x-codex-credits-") && !strings.HasPrefix(name, "x-ratelimit-") && !strings.HasPrefix(name, "x-rate-limit-") && name != "retry-after" && name != "retry-after-ms" {
			return true
		}
		add := func(value gjson.Result) {
			if value.Type == gjson.Number || value.Type == gjson.String || value.Type == gjson.True || value.Type == gjson.False {
				headers.Add(name, value.String())
			}
		}
		if value.IsArray() {
			value.ForEach(func(_, element gjson.Result) bool { add(element); return true })
		} else {
			add(value)
		}
		return true
	})
	for name, values := range headers {
		if responsesWSProbeSensitiveHeader(name) || len(values) < 2 {
			continue
		}
		for _, value := range values[1:] {
			if value != values[0] {
				headers.Del(name)
				break
			}
		}
	}
	return headers
}

func (info *responsesWSProbeGeneration) observeClose(err error, redact func(string) string) {
	if code := coderws.CloseStatus(err); code != -1 {
		info.CloseCode = int(code)
		var closeErr coderws.CloseError
		if errors.As(err, &closeErr) {
			info.CloseReason = redact(closeErr.Reason)
		}
	}
}

// Keep meaningful provider errors without dumping unrelated response fields.
// A bounded transport error body can be truncated mid-JSON; extract only a
// complete string from known error paths even in that case.
func responsesWSProbeHandshakeReason(body []byte) string {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return ""
	}
	switch trimmed[0] {
	case '{', '[':
		return responsesWSProbeEventErrorReason(body)
	case '"':
		if value := gjson.Parse(trimmed); value.Type == gjson.String && gjson.Valid(value.Raw) {
			return value.Str
		}
		return ""
	default:
		// Plain-text compatible upstream errors retain the existing credential
		// redaction and truncation applied by the caller.
		return trimmed
	}
}

func responsesWSProbeErrorString(value gjson.Result) string {
	if value.Type == gjson.String && gjson.Valid(value.Raw) {
		return strings.TrimSpace(value.Str)
	}
	return ""
}

func responsesWSProbeEventErrorReason(body []byte) string {
	var message, code string
	for _, path := range []string{"response.error.message", "error.message", "error_description", "detail.message", "detail.msg", "detail", "message", "response.incomplete_details.reason", "error"} {
		if message = responsesWSProbeErrorString(gjson.GetBytes(body, path)); message != "" {
			break
		}
	}
	if message == "" {
		// FastAPI and other validators may report multiple structured issues.
		// Retain the first actual reason, without including request field values.
		for _, path := range []string{"detail", "errors", "error.details", ""} {
			result := gjson.ParseBytes(body)
			if path != "" {
				result = result.Get(path)
			}
			if !result.IsArray() {
				continue
			}
			result.ForEach(func(_, item gjson.Result) bool {
				message = responsesWSProbeErrorString(item)
				for _, key := range []string{"message", "msg", "reason"} {
					if message != "" {
						break
					}
					message = responsesWSProbeErrorString(item.Get(key))
				}
				return message == ""
			})
			if message != "" {
				break
			}
		}
	}
	for _, path := range []string{"response.error.code", "error.code", "code", "error"} {
		if code = responsesWSProbeErrorString(gjson.GetBytes(body, path)); code != "" {
			break
		}
	}
	if code == "" || code == message {
		return message
	}
	if message == "" {
		return code
	}
	return code + ": " + message
}
