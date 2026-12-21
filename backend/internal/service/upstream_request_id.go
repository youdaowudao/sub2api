package service

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/google/uuid"
	"golang.org/x/net/http/httpguts"
)

const (
	AccountExtraUpstreamRequestIDHeader    = "upstream_request_id_header"
	AccountExtraUpstreamRequestIDDetection = "upstream_request_id_detection"
	// Recheck is an edit command, never persisted in accounts.extra.
	AccountExtraUpstreamRequestIDRecheck = "upstream_request_id_recheck"
	maxUpstreamRequestIDHeaderNameLen    = 64
	maxUsageUpstreamRequestIDLen         = 128 // VARCHAR(128), in characters
	sub2APIRequestIDHeader               = "X-Client-Request-ID"
	newAPIRequestIDHeader                = "X-Oneapi-Request-Id"
)

// UpstreamRequestIDDetectionRepository records the first observation against the
// exact configuration generation seen by the request. A manual edit wins over
// an in-flight observation. Only the successful writer refreshes the cache.
type UpstreamRequestIDDetectionRepository interface {
	SaveUpstreamRequestIDDetection(context.Context, *Account, map[string]any) (map[string]any, error)
}

func UpstreamRequestIDHeaderName(account *Account) string {
	if account == nil {
		return ""
	}
	return strings.TrimSpace(account.GetExtraString(AccountExtraUpstreamRequestIDHeader))
}

// A new generation also fences requests already in flight when an administrator
// changes the header or asks to check again.
func NewPendingUpstreamRequestIDDetection() map[string]any {
	return map[string]any{"generation": uuid.NewString()}
}

func upstreamRequestIDDetection(account *Account) map[string]any {
	if account == nil {
		return nil
	}
	state, _ := account.Extra[AccountExtraUpstreamRequestIDDetection].(map[string]any)
	return state
}

// Both manual and automatically selected headers use the same value validation.
// Divergent duplicate values and unrepresentable IDs cannot be used for an exact
// lookup. Identical repeated values are unambiguous.
func upstreamRequestIDValue(h http.Header, name string) (string, string) {
	if name == "" {
		return "", ""
	}
	var id string
	for _, raw := range h.Values(name) {
		value := strings.TrimSpace(raw)
		if value == "" {
			continue
		}
		if id != "" && id != value {
			return "", "conflicting_values"
		}
		if !utf8.ValidString(value) || utf8.RuneCountInString(value) > maxUsageUpstreamRequestIDLen || !httpguts.ValidHeaderFieldValue(value) {
			return "", "invalid_value"
		}
		id = value
	}
	if id == "" {
		return "", "missing_header"
	}
	return id, ""
}

// Direct official endpoints have their own request-ID conventions. The account
// platform alone describes the protocol, and custom gateways may use any of it.
func officialUpstreamRequestIDHeader(account *Account) string {
	if account.Type == AccountTypeBedrock {
		return "x-amzn-requestid"
	}
	if urls, ok := account.Credentials["api_base_urls"].(map[string]any); ok && len(urls) != 0 {
		return ""
	}
	base := strings.TrimSpace(account.GetCredential("base_url"))
	if account.IsCustomBaseURLEnabled() {
		base = strings.TrimSpace(account.GetCustomBaseURL())
		if base == "" {
			return ""
		}
	}
	if base != "" {
		u, err := url.Parse(base)
		if err != nil {
			return ""
		}
		host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
		for domain, header := range map[string]string{
			"openai.com": "x-request-id", "anthropic.com": "request-id",
			"googleapis.com": "x-goog-request-id", "x.ai": "xai-request-id", "grok.com": "xai-request-id",
		} {
			if host == domain || strings.HasSuffix(host, "."+domain) {
				return header
			}
		}
		return ""
	}
	if account.Type == AccountTypeUpstream {
		return ""
	}
	switch account.Platform {
	case PlatformOpenAI:
		return "x-request-id"
	case PlatformAnthropic:
		return "request-id"
	case PlatformGemini, PlatformAntigravity:
		return "x-goog-request-id"
	case PlatformGrok:
		return "xai-request-id"
	default:
		return ""
	}
}

func hasSub2APIBillingSnapshot(account *Account) bool {
	snapshot, _ := account.Extra[UpstreamBillingProbeExtraKey].(map[string]any)
	data, _ := snapshot["data"].(map[string]any)
	return snapshot["status"] == UpstreamBillingProbeStatusOK && data["object"] == "sub2api.key_billing" && data["billing_scope"] == "token"
}

// Inspect competing header names only on the first eligible response of the
// configuration generation. General trace IDs can belong to a deeper relay.
func detectUpstreamRequestIDHeader(account *Account, h http.Header) (header, warning string) {
	sub2 := len(h.Values(sub2APIRequestIDHeader)) != 0
	newAPI := len(h.Values(newAPIRequestIDHeader)) != 0
	manualNewAPI, manualSet := account.Extra[UpstreamNewAPIManualExtraKey].(bool)
	knownNewAPI := manualNewAPI || (!manualSet && HasUpstreamNewAPIGroup(account))
	knownSub2 := hasSub2APIBillingSnapshot(account)
	if sub2 && newAPI {
		switch {
		case knownNewAPI && !knownSub2:
			return newAPIRequestIDHeader, "multiple_headers"
		case knownSub2 && !knownNewAPI:
			return sub2APIRequestIDHeader, "multiple_headers"
		default:
			return "", "multiple_headers"
		}
	}
	// A validated site classification can identify its own header even when the
	// first response lacks an ID. The warning is retained and future values use
	// this fixed header. Header-only historical New API evidence is weaker.
	if knownNewAPI && !knownSub2 {
		return newAPIRequestIDHeader, ""
	}
	if knownSub2 && !knownNewAPI {
		return sub2APIRequestIDHeader, ""
	}
	if knownNewAPI && knownSub2 {
		return "", "site_conflict"
	}
	// When an explicit official destination is known, its native header wins
	// over client-correlation headers returned by the API.
	if official := officialUpstreamRequestIDHeader(account); official != "" {
		if official == "xai-request-id" && len(h.Values(official)) == 0 && len(h.Values("x-request-id")) != 0 {
			return "x-request-id", ""
		}
		return official, ""
	}
	if sub2 {
		return sub2APIRequestIDHeader, ""
	}
	if newAPI && (!manualSet || manualNewAPI) {
		return newAPIRequestIDHeader, ""
	}
	if account.IsNewAPIUpstream() && !sub2 {
		return newAPIRequestIDHeader, ""
	}
	return "", "unrecognized"
}

// resolveUpstreamRequestID returns an ID and a state change only on the first
// eligible response or the first later failure of the fixed header. A terminal
// failure with no selected header is inert until an administrator resets it.
func resolveUpstreamRequestID(account *Account, h http.Header) (string, map[string]any) {
	if account == nil || h == nil {
		return "", nil
	}
	state := upstreamRequestIDDetection(account)
	manual := UpstreamRequestIDHeaderName(account)
	if state["checked"] == true {
		header, _ := state["header"].(string)
		if manual != "" {
			header = manual
		}
		id, issue := upstreamRequestIDValue(h, header)
		if issue == "" || state["warning"] != nil {
			return id, nil
		}
		next := map[string]any{"checked": true, "header": header, "warning": issue}
		if generation := state["generation"]; generation != nil {
			next["generation"] = generation
		}
		return id, next
	}

	header, warning := detectUpstreamRequestIDHeader(account, h)
	observed := header
	if manual != "" {
		header = manual
		if observed != "" && len(h.Values(observed)) != 0 && !strings.EqualFold(observed, manual) {
			warning = "manual_mismatch"
		} else if warning == "unrecognized" {
			warning = ""
		}
	}
	id, issue := upstreamRequestIDValue(h, header)
	if warning == "" {
		warning = issue
	}
	next := map[string]any{"checked": true, "header": header}
	if generation := state["generation"]; generation != nil {
		next["generation"] = generation
	}
	if warning != "" {
		next["warning"] = warning
	}
	if warning == "manual_mismatch" {
		next["observed_header"] = observed
	}
	return id, next
}

// UpstreamRequestIDFromHeaders is the value resolver; the usage entry points
// below persist its first observation and continue using the fixed header.
func UpstreamRequestIDFromHeaders(account *Account, h http.Header) string {
	id, _ := resolveUpstreamRequestID(account, h)
	return id
}

func usageUpstreamRequestIDPtr(ctx context.Context, repo AccountRepository, account *Account, h http.Header, wsMode, autoEligible bool) *string {
	if wsMode {
		return nil
	}
	var id string
	if !autoEligible {
		// The legacy explicit override remains available for multi-request
		// billing paths. A poll/download response cannot train auto detection.
		id, _ = upstreamRequestIDValue(h, UpstreamRequestIDHeaderName(account))
	} else {
		var next map[string]any
		id, next = resolveUpstreamRequestID(account, h)
		if next != nil {
			if writer, ok := repo.(UpstreamRequestIDDetectionRepository); ok && account.ID > 0 {
				saved, _ := writer.SaveUpstreamRequestIDDetection(ctx, account, next)
				if upstreamRequestIDDetection(account)["checked"] != true {
					if saved != nil {
						// Concurrent first requests use the winning header with their
						// own response values, never the first request's identifier.
						header, _ := saved["header"].(string)
						id, _ = upstreamRequestIDValue(h, header)
					} else if UpstreamRequestIDHeaderName(account) == "" {
						// Another process or a concurrent edit won the CAS. Its
						// configuration will be consumed on the next account load.
						id = ""
					}
				}
			}
		}
	}
	if id == "" {
		return nil
	}
	return &id
}

// ValidateUpstreamRequestIDHeaderExtra validates the operator's manual header.
func ValidateUpstreamRequestIDHeaderExtra(extra map[string]any) error {
	if extra == nil {
		return nil
	}
	raw, ok := extra[AccountExtraUpstreamRequestIDHeader]
	if !ok || raw == nil {
		return nil
	}
	name, ok := raw.(string)
	if !ok {
		return infraerrors.BadRequest("INVALID_UPSTREAM_REQUEST_ID_HEADER",
			"upstream_request_id_header must be a string")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		delete(extra, AccountExtraUpstreamRequestIDHeader)
		return nil
	}
	if len(name) > maxUpstreamRequestIDHeaderNameLen || !httpguts.ValidHeaderFieldName(name) {
		return infraerrors.BadRequest("INVALID_UPSTREAM_REQUEST_ID_HEADER",
			"upstream_request_id_header must be a valid HTTP header name of at most 64 bytes")
	}
	extra[AccountExtraUpstreamRequestIDHeader] = name
	return nil
}
