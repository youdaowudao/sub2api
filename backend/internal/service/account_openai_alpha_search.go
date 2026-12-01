package service

import infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"

const (
	OpenAIAlphaSearchModeExtraKey = "openai_alpha_search_mode"
	OpenAIAlphaSearchModeDefault  = "default"
	OpenAIAlphaSearchModeDisabled = "disabled"
	OpenAIAlphaSearchModeOnly     = "only"
)

// isOrdinaryOpenAIAPIKey is shared by the routing override and the explicit
// account search test. A video setting's presence, including JSON null, keeps
// the account in the existing video capability path.
func (a *Account) isOrdinaryOpenAIAPIKey() bool {
	return a != nil && a.Platform == PlatformOpenAI && a.Type == AccountTypeAPIKey &&
		!a.IsShadow() && !a.HasOpenAIVideoRelaySettings()
}

func validateOpenAIAlphaSearchModeExtra(extra map[string]any) error {
	raw, exists := extra[OpenAIAlphaSearchModeExtraKey]
	if !exists {
		return nil
	}
	if mode, ok := raw.(string); ok {
		switch mode {
		case OpenAIAlphaSearchModeDefault, OpenAIAlphaSearchModeDisabled, OpenAIAlphaSearchModeOnly:
			return nil
		}
	}
	return infraerrors.BadRequest("OPENAI_ALPHA_SEARCH_MODE_INVALID", "独立搜索调度设置无效，请选择默认、禁止承接或只承接")
}
