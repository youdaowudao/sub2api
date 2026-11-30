package service

import (
	"encoding/json"
	"github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const SettingKeyCaptchaScenePolicy = "captcha_scene_policy"

type CaptchaScene string

const (
	CaptchaRegister       CaptchaScene = "register"
	CaptchaLogin          CaptchaScene = "login"
	CaptchaForgotPassword CaptchaScene = "forgot_password"
)

type CaptchaScenePolicy struct {
	Provider       string `json:"provider"`
	Register       bool   `json:"register"`
	Login          bool   `json:"login"`
	ForgotPassword bool   `json:"forgot_password"`
}

func (p CaptchaScenePolicy) Requires(scene CaptchaScene) bool {
	switch scene {
	case CaptchaRegister:
		return p.Register
	case CaptchaLogin:
		return p.Login
	case CaptchaForgotPassword:
		return p.ForgotPassword
	default:
		return true
	}
}
func (p CaptchaScenePolicy) AnyEnabled() bool { return p.Register || p.Login || p.ForgotPassword }
func ParseCaptchaScenePolicy(raw []byte) (*CaptchaScenePolicy, error) {
	invalid := errors.BadRequest("CAPTCHA_POLICY_INVALID", "人机验证场景配置无效，请检查服务商及各场景开关")
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || len(fields) != 4 {
		return nil, invalid
	}
	for _, k := range []string{"register", "login", "forgot_password"} {
		var value *bool
		if json.Unmarshal(fields[k], &value) != nil || value == nil {
			return nil, invalid
		}
	}
	var policy CaptchaScenePolicy
	if json.Unmarshal(raw, &policy) != nil {
		return nil, invalid
	}
	switch policy.Provider {
	case "turnstile", "tencent", "aliyun":
	default:
		return nil, invalid
	}
	return &policy, nil
}
func captchaScenePolicyFromSettings(values map[string]string) (*CaptchaScenePolicy, bool) {
	raw, ok := values[SettingKeyCaptchaScenePolicy]
	if !ok {
		return nil, false
	}
	p, err := ParseCaptchaScenePolicy([]byte(raw))
	return p, err != nil
}
func (s *SettingService) ValidateCaptchaScenePolicy(p *CaptchaScenePolicy) error {
	if p != nil && s.cfg != nil && s.cfg.Server.Mode == "release" && s.cfg.Turnstile.Required && (!p.Register || !p.Login || !p.ForgotPassword) {
		return errors.BadRequest("CAPTCHA_POLICY_REQUIRED", "服务器要求人机验证，不能关闭注册、登录或找回密码验证")
	}
	return nil
}
func (c CaptchaProviderConfig) selectConfiguredProvider() CaptchaProviderConfig {
	if c.Policy != nil {
		c.TurnstileEnabled = c.Policy.Provider == "turnstile"
		c.Tencent.Enabled = c.Policy.Provider == "tencent"
		c.Aliyun.Enabled = c.Policy.Provider == "aliyun"
	}
	return c
}
