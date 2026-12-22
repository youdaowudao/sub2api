package service

import (
	"context"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
)

// ReloadAfterPredecessors refreshes the two locally cached system policies
// once the supervisor has reaped every preceding worker.
func (s *SettingService) ReloadAfterPredecessors(ctx context.Context) error {
	s.settingsWriteMu.Lock()
	defer s.settingsWriteMu.Unlock()
	s.videoSuccess.save.Lock()
	defer s.videoSuccess.save.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	values, err := s.settingRepo.GetMultiple(ctx, []string{
		SettingKeyAPIKeyACLTrustForwardedIP, SettingKeyForwardedClientIPHeaders, videoSuccessSettingKey,
	})
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.cfg != nil {
		value := s.cfg.ForwardedClientIPSettings()
		if raw, ok := values[SettingKeyAPIKeyACLTrustForwardedIP]; ok {
			value.TrustForwardedIP = raw == "true"
		}
		if raw, ok := values[SettingKeyForwardedClientIPHeaders]; ok {
			headers, err := parseForwardedClientIPHeadersSetting(raw)
			if err != nil {
				value.TrustForwardedIP, value.Headers = false, nil
			} else {
				value.Headers = headers
			}
		}
		s.cfg.SetForwardedClientIPSettings(value.TrustForwardedIP, value.Headers)
	}
	var stats videoSuccessStored
	raw := values[videoSuccessSettingKey]
	unavailable := raw != "" && (adminaccess.DecodeStrictJSON([]byte(raw), &stats) != nil || !stats.valid() || !validStoredVideoStatsSites(stats.Sites))
	if unavailable {
		stats = videoSuccessStored{}
	}
	s.publishVideoSuccessConfig(stats, unavailable)
	return nil
}

func (s *UserAccountBlockService) ReloadAfterPredecessors(ctx context.Context) error {
	return s.recoverFromCache(ctx)
}
