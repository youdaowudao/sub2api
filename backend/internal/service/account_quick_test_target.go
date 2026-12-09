package service

import (
	"slices"
	"strings"
	"unicode"

	"github.com/gin-gonic/gin"
)

const quickAccountTestStateKey = "admin_quick_account_test"

type quickAccountTestTargetContextKey struct{}
type quickAccountTestState struct {
	target          string
	output, failed  bool
	preview         bool
	previewProtocol string
}

func isAccountTestModelPreview(c *gin.Context) bool {
	state := quickAccountTest(c)
	return state != nil && state.preview
}

func accountTestPreviewModelAllowed(account *Account, model string) bool {
	if account == nil || account.IsCredentialShadow() || account.IsSyntheticUITest() || account.IsOpenAIAgentIdentity() ||
		account.IsBedrock() || (account.Platform == PlatformAntigravity && account.Type != AccountTypeAPIKey) ||
		(account.ProxyID != nil && account.Proxy == nil) || strings.Contains(model, "://") || strings.IndexFunc(model, unicode.IsControl) >= 0 {
		return false
	}
	return GroupProbeModelReason(account.Platform, model) == ""
}

func quickAccountTest(c *gin.Context) *quickAccountTestState {
	if c == nil {
		return nil
	}
	raw, _ := c.Get(quickAccountTestStateKey)
	state, _ := raw.(*quickAccountTestState)
	return state
}

func accountTestTargetAllowed(account *Account, mapping, target string) bool {
	if account == nil || mapping == "" || target == "" || strings.TrimSpace(target) != target || strings.Contains(target, "*") || strings.Contains(target, "://") {
		return false
	}
	if rawGeminiPrimary(account.Credentials, mapping) == target {
		return true
	}
	cfg := account.geminiFallbackConfig(mapping)
	return cfg.revision != "" && slices.Contains(cfg.targets, target)
}

func accountTestMappedModel(c *gin.Context, account *Account, model string) string {
	if state := quickAccountTest(c); state != nil {
		return state.target
	}
	return account.GetMappedModel(model)
}

func accountTestGrokMediaModel(c *gin.Context, account *Account, model string, image bool) string {
	if state := quickAccountTest(c); state != nil {
		return state.target
	}
	if image {
		return resolveGrokImageTestModel(account, model)
	}
	return resolveGrokVideoTestModel(account, model)
}

func resetQuickTestOutput(c *gin.Context) {
	if state := quickAccountTest(c); state != nil {
		state.output = false
	}
}

func (s *AccountTestService) completeAccountTest(c *gin.Context) error {
	if state := quickAccountTest(c); state != nil && (!state.output || state.failed) {
		return s.sendErrorAndEnd(c, "上游未返回有效生成结果")
	}
	s.sendEvent(c, TestEvent{Type: "test_complete", Success: true})
	return nil
}

// Explicit speech model tokens cannot be sent through the ordinary text test.
// Do not guess the protocol for arbitrary model names.
func isOpenAIQuickSpeechTarget(target string) bool {
	return slices.Contains(strings.FieldsFunc(strings.ToLower(target), func(r rune) bool { return strings.ContainsRune("-_.:/", r) }), "tts")
}
