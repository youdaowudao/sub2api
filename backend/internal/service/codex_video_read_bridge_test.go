//go:build unit && !red_old

package service

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type videoBridgeTestChannelRepo struct {
	ChannelRepository
	channels  []Channel
	platforms map[int64]string
	listErr   error
}

func (r *videoBridgeTestChannelRepo) ListAll(context.Context) ([]Channel, error) {
	if r.listErr != nil {
		return nil, r.listErr
	}
	return r.channels, nil
}

func (r *videoBridgeTestChannelRepo) GetGroupPlatforms(context.Context, []int64) (map[int64]string, error) {
	return r.platforms, nil
}

type videoBridgeTestAccountRepo struct {
	AccountRepository
	accounts            []Account
	listCandidatesCalls int
}

func (r *videoBridgeTestAccountRepo) ListModelAvailabilityCandidates(_ context.Context, groupID *int64, platforms []string, includeGrouped bool) ([]Account, error) {
	r.listCandidatesCalls++
	var out []Account
	for _, acc := range r.accounts {
		if acc.Status != StatusActive || !acc.Schedulable {
			continue
		}
		if len(platforms) > 0 {
			matched := false
			for _, p := range platforms {
				if acc.Platform == p {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		if groupID == nil {
			if !includeGrouped && len(acc.GroupIDs) > 0 {
				continue
			}
			out = append(out, acc)
			continue
		}
		for _, gid := range acc.GroupIDs {
			if gid == *groupID {
				out = append(out, acc)
				break
			}
		}
	}
	return out, nil
}

func TestSupportsOpenAIEndpointCapabilityCodexVideoRead(t *testing.T) {
	validBase := func() *Account {
		return &Account{
			ID:       1,
			Platform: PlatformOpenAI,
			Type:     AccountTypeOAuth,
			Credentials: map[string]any{
				"access_token":       "oauth-access-token",
				"chatgpt_account_id": "acct_123",
			},
		}
	}

	tests := []struct {
		name   string
		mutate func(*Account) *Account
		want   bool
	}{
		{
			name:   "direct openai oauth with chatgpt_account_id is supported",
			mutate: func(a *Account) *Account { return a },
			want:   true,
		},
		{
			name:   "nil account is unsupported",
			mutate: func(*Account) *Account { return nil },
			want:   false,
		},
		{
			name: "non-openai platform is unsupported",
			mutate: func(a *Account) *Account {
				a.Platform = PlatformAnthropic
				return a
			},
			want: false,
		},
		{
			name: "apikey account is unsupported",
			mutate: func(a *Account) *Account {
				a.Type = AccountTypeAPIKey
				return a
			},
			want: false,
		},
		{
			name: "setup_token account is unsupported",
			mutate: func(a *Account) *Account {
				a.Type = AccountTypeSetupToken
				return a
			},
			want: false,
		},
		{
			name: "missing chatgpt_account_id is unsupported",
			mutate: func(a *Account) *Account {
				delete(a.Credentials, "chatgpt_account_id")
				return a
			},
			want: false,
		},
		{
			name: "openai pat credential is unsupported",
			mutate: func(a *Account) *Account {
				a.Credentials["auth_mode"] = OpenAIAuthModePersonalAccessToken
				return a
			},
			want: false,
		},
		{
			name: "agent identity account is unsupported",
			mutate: func(a *Account) *Account {
				a.Credentials["auth_mode"] = OpenAIAuthModeAgentIdentity
				return a
			},
			want: false,
		},
		{
			name: "passthrough account is unsupported",
			mutate: func(a *Account) *Account {
				a.Extra = map[string]any{"openai_passthrough": true}
				return a
			},
			want: false,
		},
		{
			name: "shadow account is unsupported",
			mutate: func(a *Account) *Account {
				parentID := int64(99)
				a.ParentAccountID = &parentID
				return a
			},
			want: false,
		},
		{
			name: "account extra override false disables capability",
			mutate: func(a *Account) *Account {
				a.Extra = map[string]any{"codex_video_read_bridge": false}
				return a
			},
			want: false,
		},
		{
			name: "nested openai override false disables capability",
			mutate: func(a *Account) *Account {
				a.Extra = map[string]any{
					"openai": map[string]any{"codex_video_read_bridge_enabled": false},
				}
				return a
			},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			acc := tt.mutate(validBase())
			require.Equal(t, tt.want, acc.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityCodexVideoRead))
		})
	}
}

func TestCodexVideoReadBridgeFeatureGatePrecedence(t *testing.T) {
	ctx := context.Background()
	groupID := int64(501)
	openAIKey := &APIKey{
		ID:      11,
		GroupID: &groupID,
		Group:   &Group{ID: groupID, Platform: PlatformOpenAI},
	}
	anthropicKey := &APIKey{
		ID:      12,
		GroupID: &groupID,
		Group:   &Group{ID: groupID, Platform: PlatformAnthropic},
	}

	makeService := func(global bool, channelOverride *bool, accounts []Account) *OpenAIGatewayService {
		cfg := &config.Config{}
		cfg.Gateway.CodexVideoReadBridgeEnabled = global

		var channelSvc *ChannelService
		if channelOverride != nil {
			channelSvc = NewChannelService(&videoBridgeTestChannelRepo{
				channels: []Channel{{
					ID:       1,
					Status:   StatusActive,
					GroupIDs: []int64{groupID},
					FeaturesConfig: map[string]any{
						"codex_video_read_bridge": *channelOverride,
					},
				}},
				platforms: map[int64]string{groupID: PlatformOpenAI},
			}, nil, nil, nil, nil)
		}
		return &OpenAIGatewayService{
			cfg:            cfg,
			channelService: channelSvc,
			accountRepo:    &videoBridgeTestAccountRepo{accounts: accounts},
		}
	}

	boolPtr := func(v bool) *bool { return &v }
	oauthAccount := func(override *bool) *Account {
		acc := &Account{
			ID:          101,
			Platform:    PlatformOpenAI,
			Type:        AccountTypeOAuth,
			Status:      StatusActive,
			Schedulable: true,
			GroupIDs:    []int64{groupID},
			Credentials: map[string]any{
				"access_token":       "tok",
				"chatgpt_account_id": "acct_1",
			},
		}
		if override != nil {
			acc.Extra = map[string]any{"codex_video_read_bridge": *override}
		}
		return acc
	}

	t.Run("default global false", func(t *testing.T) {
		svc := makeService(false, nil, nil)
		require.False(t, svc.IsCodexVideoReadBridgeEnabled(ctx, oauthAccount(nil), openAIKey))
		require.False(t, svc.IsCodexVideoReadBridgeEnabledForAPIKey(ctx, openAIKey))
	})

	t.Run("global true", func(t *testing.T) {
		svc := makeService(true, nil, nil)
		require.True(t, svc.IsCodexVideoReadBridgeEnabled(ctx, oauthAccount(nil), openAIKey))
		require.True(t, svc.IsCodexVideoReadBridgeEnabledForAPIKey(ctx, openAIKey))
		require.False(t, svc.IsCodexVideoReadBridgeEnabledForAPIKey(ctx, anthropicKey))
	})

	t.Run("channel override beats global", func(t *testing.T) {
		svcEnable := makeService(false, boolPtr(true), nil)
		require.True(t, svcEnable.IsCodexVideoReadBridgeEnabled(ctx, oauthAccount(nil), openAIKey))
		require.True(t, svcEnable.IsCodexVideoReadBridgeEnabledForAPIKey(ctx, openAIKey))

		svcDisable := makeService(true, boolPtr(false), nil)
		require.False(t, svcDisable.IsCodexVideoReadBridgeEnabled(ctx, oauthAccount(nil), openAIKey))
		require.False(t, svcDisable.IsCodexVideoReadBridgeEnabledForAPIKey(ctx, openAIKey))
	})

	t.Run("account override beats channel and global", func(t *testing.T) {
		optInAcc := *oauthAccount(boolPtr(true))
		svc := makeService(false, boolPtr(false), []Account{optInAcc})
		require.True(t, svc.IsCodexVideoReadBridgeEnabled(ctx, &optInAcc, openAIKey))
		require.True(t, svc.IsCodexVideoReadBridgeEnabledForAPIKey(ctx, openAIKey))

		optOutAcc := *oauthAccount(boolPtr(false))
		svcGlobalOn := makeService(true, boolPtr(true), []Account{optOutAcc})
		require.False(t, svcGlobalOn.IsCodexVideoReadBridgeEnabled(ctx, &optOutAcc, openAIKey))
	})

	t.Run("apikey account opt-in does not enable staging", func(t *testing.T) {
		apiKeyAcc := Account{
			ID:          202,
			Platform:    PlatformOpenAI,
			Type:        AccountTypeAPIKey,
			Status:      StatusActive,
			Schedulable: true,
			GroupIDs:    []int64{groupID},
			Credentials: map[string]any{"api_key": "sk-test"},
			Extra:       map[string]any{"codex_video_read_bridge": true},
		}
		svc := makeService(false, nil, []Account{apiKeyAcc})
		require.False(t, svc.IsCodexVideoReadBridgeEnabledForAPIKey(ctx, openAIKey))
	})
}

func TestCodexVideoReadBridgeExplicitNilAndAdminCacheInvalidation(t *testing.T) {
	t.Run("explicit top-level nil does not fall through to nested legacy openai override", func(t *testing.T) {
		acc := &Account{
			Platform: PlatformOpenAI,
			Type:     AccountTypeOAuth,
			Extra: map[string]any{
				CodexVideoReadBridgeExtraKey: nil,
				PlatformOpenAI: map[string]any{
					CodexVideoReadBridgeExtraKey: true,
				},
			},
		}
		require.Nil(t, acc.CodexVideoReadBridgeOverride())
	})

	t.Run("adminServiceImpl invalidates OpenAIGatewayService video opt-in cache via runtimeBlocker", func(t *testing.T) {
		ctx := context.Background()
		groupID := int64(909)
		apiKey := &APIKey{
			ID:      1,
			GroupID: &groupID,
			Group:   &Group{ID: groupID, Platform: PlatformOpenAI},
		}
		repo := &videoBridgeTestAccountRepo{
			accounts: []Account{{
				ID:          1,
				Platform:    PlatformOpenAI,
				Type:        AccountTypeOAuth,
				Status:      StatusActive,
				Schedulable: true,
				GroupIDs:    []int64{groupID},
				Credentials: map[string]any{"access_token": "tok", "chatgpt_account_id": "acct_1"},
			}},
		}
		gwSvc := &OpenAIGatewayService{
			cfg:         &config.Config{},
			accountRepo: repo,
		}
		require.False(t, gwSvc.IsCodexVideoReadBridgeEnabledForAPIKey(ctx, apiKey))

		// Simulate account toggle enabled in DB while 5s negative cache entry is still fresh.
		repo.accounts[0].Extra = map[string]any{CodexVideoReadBridgeExtraKey: true}
		require.False(t, gwSvc.IsCodexVideoReadBridgeEnabledForAPIKey(ctx, apiKey), "cached negative result before invalidation")

		adminSvc := &adminServiceImpl{runtimeBlocker: gwSvc}
		adminSvc.invalidateOpenAIVideoOptInCache()

		require.True(t, gwSvc.IsCodexVideoReadBridgeEnabledForAPIKey(ctx, apiKey), "invalidation must immediately expose account opt-in")
	})
}
