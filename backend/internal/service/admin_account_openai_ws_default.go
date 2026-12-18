package service

import (
	"context"
	"log/slog"
	"maps"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/util/logredact"
)

func (s *adminServiceImpl) applyOpenAIWSNewAccountDefault(ctx context.Context, platform, accountType string, extra map[string]any) (map[string]any, error) {
	if platform != PlatformOpenAI || s.settingService == nil {
		return extra, nil
	}

	var modeKey, enabledKey string
	switch accountType {
	case AccountTypeAPIKey:
		modeKey = "openai_apikey_responses_websockets_v2_mode"
		enabledKey = "openai_apikey_responses_websockets_v2_enabled"
	case AccountTypeOAuth, AccountTypeSetupToken:
		modeKey = "openai_oauth_responses_websockets_v2_mode"
		enabledKey = "openai_oauth_responses_websockets_v2_enabled"
	default:
		return extra, nil
	}
	for _, key := range [...]string{modeKey, enabledKey, "responses_websockets_v2_enabled", "openai_ws_enabled"} {
		if _, present := extra[key]; present {
			return extra, nil
		}
	}

	mode, err := s.settingService.GetOpenAIWSNewAccountDefaultMode(ctx)
	if err != nil {
		// Info does not add a write to the ops log for this component.
		slog.InfoContext(ctx, "admin_account.openai_ws_default_read_failed", "error", logredact.RedactText(err.Error()))
		return nil, infraerrors.ServiceUnavailable("OPENAI_WS_NEW_ACCOUNT_DEFAULT_UNAVAILABLE", "读取新建 OpenAI 账号的默认 WS 模式失败，账号未创建，可重新创建")
	}

	out := make(map[string]any, len(extra)+2)
	maps.Copy(out, extra)
	out[modeKey] = mode
	out[enabledKey] = mode != OpenAIWSIngressModeOff
	return out, nil
}
