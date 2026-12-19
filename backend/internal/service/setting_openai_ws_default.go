package service

import (
	"context"
	"errors"
	"strings"
)

// Invalid values also return off for readers; writers must check valid.
func parseOpenAIWSNewAccountDefaultMode(value string) (mode string, valid bool) {
	switch mode = strings.ToLower(strings.TrimSpace(value)); mode {
	case "":
		return OpenAIWSIngressModeOff, true
	case OpenAIWSIngressModeOff, OpenAIWSIngressModeCtxPool, OpenAIWSIngressModePassthrough, OpenAIWSIngressModeHTTPBridge:
		return mode, true
	default:
		return OpenAIWSIngressModeOff, false
	}
}

func (s *SettingService) GetOpenAIWSNewAccountDefaultMode(ctx context.Context) (string, error) {
	value, err := s.settingRepo.GetValue(ctx, SettingKeyOpenAIWSNewAccountDefaultMode)
	if errors.Is(err, ErrSettingNotFound) {
		return OpenAIWSIngressModeOff, nil
	}
	if err != nil {
		return "", err
	}
	mode, _ := parseOpenAIWSNewAccountDefaultMode(value)
	return mode, nil
}
