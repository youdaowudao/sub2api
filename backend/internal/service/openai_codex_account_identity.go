package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const codexAccountIdentityNamespaceVersion = "v1"

const codexAccountIdentitySourceContextKey = "openai_codex_account_identity_source"

// prepareCodexAccountIdentitySource resolves credential shadows once per selected
// attempt. The handler reuses gin.Context across failover attempts, so every entry
// point overwrites the staged source before projecting outbound identity.
func (s *OpenAIGatewayService) prepareCodexAccountIdentitySource(ctx context.Context, c *gin.Context, account *Account) (*Account, error) {
	source := account
	if account != nil && account.IsShadow() {
		resolved, err := resolveCredentialAccount(ctx, s.accountRepo, account)
		if err != nil {
			return nil, err
		}
		source = resolved
	}
	if c != nil {
		c.Set(codexAccountIdentitySourceContextKey, source)
	}
	return source, nil
}

func codexAccountIdentitySource(c *gin.Context, fallback *Account) *Account {
	if c != nil {
		if staged, ok := c.Get(codexAccountIdentitySourceContextKey); ok {
			if source, ok := staged.(*Account); ok && source != nil {
				return source
			}
		}
	}
	return fallback
}

// codexClientSessionID returns the client's own session header, before any
// outbound rewrite.
func codexClientSessionID(c *gin.Context) string {
	if c == nil || c.Request == nil {
		return ""
	}
	return extractClientSessionID(c.Request.Header)
}

// codexAccountIdentityNamespace returns a stable, credential-scoped namespace.
// Multiple local rows that use the same ChatGPT account intentionally share the
// same namespace. Setup tokens use an irreversible bearer fingerprint because
// they have no refresh lifecycle or imported account metadata. Refreshable OAuth
// otherwise falls back only to a persistent fingerprint seed: local row IDs are
// deployment-relative and must never become upstream identity.
func codexAccountIdentityNamespace(account *Account) string {
	if account == nil || !account.IsOpenAIOAuthLike() {
		return ""
	}
	if upstreamAccountID := strings.TrimSpace(account.GetChatGPTAccountID()); upstreamAccountID != "" {
		if upstreamUserID := strings.TrimSpace(account.GetCredential("chatgpt_user_id")); upstreamUserID != "" {
			return "chatgpt:" + upstreamAccountID + ":user:" + upstreamUserID
		}
		return "chatgpt:" + upstreamAccountID
	}
	if seed, ok := codexFingerprintSeed(account.Extra); ok {
		return "seed:" + seed
	}
	if account.Type == AccountTypeSetupToken {
		if token := strings.TrimSpace(account.GetOpenAIAccessToken()); token != "" {
			sum := sha256.Sum256([]byte("openai-setup-token:" + token))
			return fmt.Sprintf("setup-token:%x", sum[:16])
		}
	}
	return ""
}

// isolateOpenAIUpstreamSessionID preserves the existing API-key isolation while
// adding the selected OAuth credential namespace. A scheduler failover therefore
// cannot send the same session/conversation identity through two upstream accounts.
func isolateOpenAIUpstreamSessionID(apiKeyID int64, account *Account, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	namespace := codexAccountIdentityNamespace(account)
	if namespace == "" {
		return isolateOpenAISessionID(apiKeyID, raw)
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("u%d:a%s:%s", apiKeyID, namespace, raw)))
	return fmt.Sprintf("%x", sum[:8])
}

func scopeCodexAccountIdentityValue(account *Account, apiKeyID int64, kind, raw string) string {
	return scopeCodexAccountIdentityValueForScope(account, fmt.Sprintf("user:%d", apiKeyID), kind, raw)
}

func scopeCodexAccountIdentityValueForScope(account *Account, scope, kind, raw string) string {
	raw = strings.TrimSpace(raw)
	namespace := codexAccountIdentityNamespace(account)
	if raw == "" || namespace == "" {
		return raw
	}
	return deriveStableUUIDv4(fmt.Sprintf(
		"sub2api:codex-account-identity:%s:%s:account:%s:kind:%s:value:%s",
		codexAccountIdentityNamespaceVersion,
		scope,
		namespace,
		kind,
		raw,
	))
}

var codexAccountIdentityFields = []struct {
	name string
	kind string
}{
	{name: "installation_id", kind: "installation"},
	{name: "x-codex-installation-id", kind: "installation"},
	{name: "session_id", kind: "session"},
	{name: "session-id", kind: "session"},
	{name: "thread_id", kind: "thread"},
	{name: "thread-id", kind: "thread"},
	{name: "turn_id", kind: "turn"},
	{name: "turn-id", kind: "turn"},
	{name: "window_id", kind: "window"},
	{name: "x-codex-window-id", kind: "window"},
	{name: "x-client-request-id", kind: "request"},
}

func applyCodexAccountIdentityFieldsForScope(values map[string]any, account *Account, scope string) bool {
	if values == nil || codexAccountIdentityNamespace(account) == "" {
		return false
	}
	changed := false
	for _, field := range codexAccountIdentityFields {
		raw, ok := values[field.name].(string)
		if !ok || strings.TrimSpace(raw) == "" {
			continue
		}
		next := scopeCodexAccountIdentityValueForScope(account, scope, field.kind, raw)
		if next != raw {
			values[field.name] = next
			changed = true
		}
	}
	return changed
}

func applyCodexAccountIdentityEmbeddedMetadataForScope(values map[string]any, account *Account, scope string, memories ...*wsMaterializer) bool {
	wsMem := firstWSMaterializer(memories)

	raw, ok := values[openAIWSTurnMetadataHeader].(string)
	if !ok || strings.TrimSpace(raw) == "" {
		return false
	}
	metadata := map[string]any{}
	if err := wsMem.unmarshal(wsMem.rawView(raw), &metadata); err != nil || metadata == nil {
		return false
	}
	if !applyCodexAccountIdentityFieldsForScope(metadata, account, scope) {
		return false
	}
	rebuilt, err := marshalCodexTurnMetadata(metadata, wsMem)
	if err != nil {
		return false
	}
	values[openAIWSTurnMetadataHeader] = wsMem.string(rebuilt)
	return true
}

// codexPromptCacheKeyKind scopes a prompt_cache_key that names the client's
// session in the session namespace, so it stays equal to the scoped session.
// Codex derives the key from its session-id header, which matches
// client_metadata.session_id except on an ephemeral fork such as thread/sample:
// the fork names itself in the metadata but keeps its parent's header and key.
func codexPromptCacheKeyKind(promptCacheKey, bodySessionID, clientSessionID string) string {
	for _, sessionID := range []string{bodySessionID, clientSessionID} {
		if strings.TrimSpace(sessionID) != "" && promptCacheKey == sessionID {
			return "session"
		}
	}
	return "prompt-cache"
}

func applyCodexAccountIdentityClientMetadataMap(requestBody map[string]any, account *Account, apiKeyID int64, clientSessionID string) bool {
	return applyCodexAccountIdentityClientMetadataMapForScope(requestBody, account, fmt.Sprintf("user:%d", apiKeyID), clientSessionID)
}

func applyCodexAccountIdentityClientMetadataMapForScope(requestBody map[string]any, account *Account, scope string, clientSessionID string) bool {
	if requestBody == nil || codexAccountIdentityNamespace(account) == "" {
		return false
	}
	changed := false
	clientMetadata, _ := requestBody["client_metadata"].(map[string]any)
	originalBodySessionID := ""
	if clientMetadata != nil {
		originalBodySessionID, _ = clientMetadata["session_id"].(string)
		if applyCodexAccountIdentityFieldsForScope(clientMetadata, account, scope) {
			changed = true
		}
		if applyCodexAccountIdentityEmbeddedMetadataForScope(clientMetadata, account, scope) {
			changed = true
		}
	}
	if raw, ok := requestBody["prompt_cache_key"].(string); ok && strings.TrimSpace(raw) != "" {
		kind := codexPromptCacheKeyKind(raw, originalBodySessionID, clientSessionID)
		next := scopeCodexAccountIdentityValueForScope(account, scope, kind, raw)
		if next != raw {
			requestBody["prompt_cache_key"] = next
			changed = true
		}
	}
	return changed
}

// applyCodexAccountIdentityClientMetadataRaw scopes only the small identity
// subobjects with gjson/sjson. The passthrough hot path never unmarshals the
// potentially multi-megabyte request body.
func applyCodexAccountIdentityClientMetadataRaw(body []byte, account *Account, apiKeyID int64, clientSessionID string, memories ...*wsMaterializer) ([]byte, bool, error) {
	return applyCodexAccountIdentityClientMetadataRawForScope(body, account, fmt.Sprintf("user:%d", apiKeyID), clientSessionID, memories...)
}

func applyCodexAccountIdentityClientMetadataRawForScope(body []byte, account *Account, scope string, clientSessionID string, memories ...*wsMaterializer) ([]byte, bool, error) {
	wsMem := firstWSMaterializer(memories)

	if len(body) == 0 || codexAccountIdentityNamespace(account) == "" {
		return body, false, nil
	}
	root := gjson.ParseBytes(body)
	if !root.IsObject() {
		return body, false, nil
	}

	next := body
	changed := false
	originalBodySessionID := ""
	if cm := wsMem.get(body, "client_metadata"); cm.IsObject() {
		clientMetadata := map[string]any{}
		if err := wsMem.unmarshal(wsMem.rawView(cm.Raw), &clientMetadata); err != nil {
			return body, false, fmt.Errorf("decode client_metadata for account identity: %w", err)
		}
		originalBodySessionID, _ = clientMetadata["session_id"].(string)
		metadataChanged := applyCodexAccountIdentityFieldsForScope(clientMetadata, account, scope)
		if applyCodexAccountIdentityEmbeddedMetadataForScope(clientMetadata, account, scope, wsMem) {
			metadataChanged = true
		}
		if metadataChanged {
			raw, err := wsMem.marshal(clientMetadata)
			if err != nil {
				return body, false, fmt.Errorf("encode account-scoped client_metadata: %w", err)
			}
			var setErr error
			next, setErr = wsMem.setRaw(next, "client_metadata", raw)
			if setErr != nil {
				return body, false, fmt.Errorf("splice account-scoped client_metadata: %w", setErr)
			}
			changed = true
		}
	}
	if promptCacheKey := wsMem.get(body, "prompt_cache_key"); promptCacheKey.Type == gjson.String && strings.TrimSpace(promptCacheKey.String()) != "" {
		raw := promptCacheKey.String()
		kind := codexPromptCacheKeyKind(raw, originalBodySessionID, clientSessionID)
		scoped := scopeCodexAccountIdentityValueForScope(account, scope, kind, raw)
		if scoped != raw {
			rewritten, err := wsMem.set(next, "prompt_cache_key", scoped)
			if err != nil {
				return body, false, fmt.Errorf("splice account-scoped prompt_cache_key: %w", err)
			}
			next = rewritten
			changed = true
		}
	}
	return next, changed, nil
}

func applyCodexAccountIdentityHeaders(headers http.Header, account *Account, apiKeyID int64) {
	applyCodexAccountIdentityHeadersForScope(headers, account, fmt.Sprintf("user:%d", apiKeyID))
}

func applyCodexAccountIdentityHeadersForScope(headers http.Header, account *Account, scope string) {
	if headers == nil || codexAccountIdentityNamespace(account) == "" {
		return
	}
	for _, field := range codexAccountIdentityFields {
		// Underscore session/conversation headers are rebuilt separately from the
		// prompt cache key by each request builder.
		if field.name == "session_id" {
			continue
		}
		raw := strings.TrimSpace(headers.Get(field.name))
		if raw != "" {
			headers.Set(field.name, scopeCodexAccountIdentityValueForScope(account, scope, field.kind, raw))
		}
	}
	if raw := strings.TrimSpace(headers.Get(openAIWSTurnMetadataHeader)); raw != "" {
		metadata := map[string]any{}
		if err := json.Unmarshal([]byte(raw), &metadata); err == nil && metadata != nil && applyCodexAccountIdentityFieldsForScope(metadata, account, scope) {
			if rebuilt, err := marshalCodexTurnMetadata(metadata); err == nil {
				headers.Set(openAIWSTurnMetadataHeader, string(rebuilt))
			}
		}
	}
}

// These HTTP forwarding helpers use the explicit internal probe namespace,
// while the existing customer wrappers above keep their exact identity format.
func codexRequestIdentityScope(c *gin.Context) string {
	if c != nil && c.Request != nil {
		if session := GroupProbeSessionFromContext(c.Request.Context()); session != "" {
			return "admin-group-probe:" + session
		}
	}
	return fmt.Sprintf("user:%d", getAPIKeyIDFromContext(c))
}

func isolateOpenAIUpstreamSessionIDForRequest(c *gin.Context, account *Account, raw string) string {
	if c != nil && c.Request != nil {
		if session := GroupProbeSessionFromContext(c.Request.Context()); session != "" {
			if strings.TrimSpace(raw) == "" {
				return ""
			}
			sum := sha256.Sum256([]byte(fmt.Sprintf("admin-group-probe:%s:account:%s:%s", session, codexAccountIdentityNamespace(account), raw)))
			return fmt.Sprintf("%x", sum[:8])
		}
	}
	return isolateOpenAIUpstreamSessionID(getAPIKeyIDFromContext(c), account, raw)
}
