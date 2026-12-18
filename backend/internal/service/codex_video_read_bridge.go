package service

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	"golang.org/x/sync/singleflight"
)

const (
	// CodexVideoReadBridgeExtraKey is the canonical account.extra key for
	// per-account OpenAI OAuth server-side video_read bridge overrides.
	CodexVideoReadBridgeExtraKey = "codex_video_read_bridge"
	// CodexVideoReadBridgeLegacyExtraKey is the legacy alias for
	// CodexVideoReadBridgeExtraKey.
	CodexVideoReadBridgeLegacyExtraKey = "codex_video_read_bridge_enabled"
	featureKeyCodexVideoReadBridge     = CodexVideoReadBridgeExtraKey
	openAIVideoGroupOptInCacheTTL      = 5 * time.Second
	openAIVideoGroupOptInCacheMaxSize  = 1024
)

type openAIVideoOptInCacheKey struct {
	groupID    int64
	hasGroup   bool
	sharedPool bool
}

func (k openAIVideoOptInCacheKey) singleflightKey() string {
	return strconv.FormatInt(k.groupID, 10) + "|" + strconv.FormatBool(k.hasGroup) + "|" + strconv.FormatBool(k.sharedPool)
}

type openAIVideoOptInCacheEntry struct {
	enabled   bool
	expiresAt time.Time
}

type openAIVideoGroupOptInCache struct {
	mu      sync.Mutex
	gen     uint64
	entries map[openAIVideoOptInCacheKey]openAIVideoOptInCacheEntry
	sf      singleflight.Group
}

func (c *openAIVideoGroupOptInCache) get(key openAIVideoOptInCacheKey, now time.Time) (bool, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok {
		return false, false
	}
	if !now.Before(entry.expiresAt) {
		delete(c.entries, key)
		return false, false
	}
	return entry.enabled, true
}

func (c *openAIVideoGroupOptInCache) getOrLoad(key openAIVideoOptInCacheKey, loader func() (enabled bool, cacheable bool)) bool {
	if loader == nil {
		return false
	}
	if c == nil {
		enabled, _ := loader()
		return enabled
	}
	if enabled, ok := c.get(key, time.Now()); ok {
		return enabled
	}
	val, _, _ := c.sf.Do(key.singleflightKey(), func() (any, error) {
		now := time.Now()
		if enabled, ok := c.get(key, now); ok {
			return enabled, nil
		}
		c.mu.Lock()
		loadGen := c.gen
		c.mu.Unlock()

		enabled, cacheable := loader()
		if !cacheable {
			return enabled, nil
		}
		storeNow := time.Now()
		c.mu.Lock()
		if c.gen == loadGen {
			if c.entries == nil {
				c.entries = make(map[openAIVideoOptInCacheKey]openAIVideoOptInCacheEntry)
			} else if len(c.entries) >= openAIVideoGroupOptInCacheMaxSize {
				for k, v := range c.entries {
					if !storeNow.Before(v.expiresAt) {
						delete(c.entries, k)
					}
				}
				if len(c.entries) >= openAIVideoGroupOptInCacheMaxSize {
					clear(c.entries)
				}
			}
			c.entries[key] = openAIVideoOptInCacheEntry{
				enabled:   enabled,
				expiresAt: storeNow.Add(openAIVideoGroupOptInCacheTTL),
			}
		}
		c.mu.Unlock()
		return enabled, nil
	})
	if enabled, ok := val.(bool); ok {
		return enabled
	}
	enabled, _ := loader()
	return enabled
}

func (c *openAIVideoGroupOptInCache) clear() {
	c.mu.Lock()
	c.gen++
	clear(c.entries)
	c.mu.Unlock()
}

// InvalidateVideoOptInCache clears cached per-group persistent account opt-in
// results for server-side video_read.
func (s *OpenAIGatewayService) InvalidateVideoOptInCache() {
	if s == nil {
		return
	}
	s.openaiVideoOptInCache.clear()
}

// CodexVideoReadBridgeOverride returns the channel-level override for OpenAI OAuth
// server-side video_read bridging. Nil means follow the global/account policy.
func (c *Channel) CodexVideoReadBridgeOverride(platform string) *bool {
	if c == nil {
		return nil
	}
	return platformBoolOverride(c.FeaturesConfig, featureKeyCodexVideoReadBridge, platform)
}

// CodexVideoReadBridgeOverride returns the account-level override for OpenAI OAuth
// server-side video_read bridging. Nil means follow the channel/global policy.
func (a *Account) CodexVideoReadBridgeOverride() *bool {
	if a == nil || a.Platform != PlatformOpenAI || a.Extra == nil {
		return nil
	}
	if raw, exists := a.Extra[featureKeyCodexVideoReadBridge]; exists {
		if v, ok := raw.(bool); ok {
			return boolOverridePtr(v)
		}
		if raw == nil {
			return nil
		}
	}
	if override := boolOverrideFromMap(a.Extra, CodexVideoReadBridgeLegacyExtraKey); override != nil {
		return override
	}
	openaiConfig, _ := a.Extra[PlatformOpenAI].(map[string]any)
	return boolOverrideFromMap(openaiConfig, featureKeyCodexVideoReadBridge, CodexVideoReadBridgeLegacyExtraKey)
}

// VideoStore returns the in-memory MP4 staging store for server-side video_read.
func (s *OpenAIGatewayService) VideoStore() *openaivideo.Store {
	if s == nil {
		return nil
	}
	s.openaiVideoStoreOnce.Do(func() {
		if s.openaiVideoStore == nil {
			s.openaiVideoStore = openaivideo.NewStore()
		}
	})
	return s.openaiVideoStore
}

// IsOpenAIOAuthRoutedToPlugin reports whether an account's OpenAI OAuth traffic
// is bound to an external transport plugin rather than direct upstream execution.
func (s *OpenAIGatewayService) IsOpenAIOAuthRoutedToPlugin(account *Account) bool {
	return s != nil && s.pluginManager != nil && s.pluginManager.ShouldRouteOpenAIOAuth(account)
}

func (s *OpenAIGatewayService) isCodexVideoReadBridgeEnabledForGroupID(ctx context.Context, groupID *int64) bool {
	if s != nil && s.channelService != nil && groupID != nil {
		ch, err := s.channelService.GetChannelForGroupStrict(ctx, *groupID)
		if err != nil {
			slog.Warn("failed to resolve codex video read bridge channel override", "group_id", *groupID, "error", err)
			return false
		}
		if override := ch.CodexVideoReadBridgeOverride(PlatformOpenAI); override != nil {
			return *override
		}
	}
	return s != nil && s.cfg != nil && s.cfg.Gateway.CodexVideoReadBridgeEnabled
}

// IsCodexVideoReadBridgeEnabled evaluates account -> channel -> global precedence
// for OpenAI OAuth server-side video_read bridging. When account is nil, only
// channel and global settings are consulted.
func (s *OpenAIGatewayService) IsCodexVideoReadBridgeEnabled(ctx context.Context, account *Account, apiKey *APIKey) bool {
	if account != nil {
		if account.Platform != PlatformOpenAI {
			return false
		}
		if override := account.CodexVideoReadBridgeOverride(); override != nil {
			return *override
		}
	}
	var groupID *int64
	if apiKey != nil {
		groupID = apiKey.GroupID
	}
	return s.isCodexVideoReadBridgeEnabledForGroupID(ctx, groupID)
}

func (s *OpenAIGatewayService) listPersistentOpenAIVideoCandidates(ctx context.Context, groupID *int64) ([]Account, error) {
	if s == nil {
		return nil, nil
	}
	if s.accountRepo != nil {
		queryGroupID := groupID
		includeGrouped := false
		if s.cfg != nil && s.cfg.UsesSharedSimpleModePool() {
			queryGroupID = nil
			includeGrouped = true
		}
		return s.accountRepo.ListModelAvailabilityCandidates(ctx, queryGroupID, []string{PlatformOpenAI}, includeGrouped)
	}
	if s.schedulerSnapshot != nil {
		return s.listSchedulableAccountsSinglePlatform(ctx, groupID, PlatformOpenAI)
	}
	return nil, nil
}

// IsCodexVideoReadBridgeEnabledForAPIKey reports whether video staging (/v1/files)
// and video_read bridging are enabled for the caller's group, accounting for
// global config, channel overrides, or explicit per-account opt-ins in the group.
func (s *OpenAIGatewayService) IsCodexVideoReadBridgeEnabledForAPIKey(ctx context.Context, apiKey *APIKey) bool {
	if s == nil || apiKey == nil {
		return false
	}
	if apiKey.Group != nil && apiKey.Group.Platform != PlatformOpenAI && apiKey.Group.Platform != PlatformComposite {
		return false
	}
	if ctx != nil && ctx.Err() != nil {
		return false
	}
	if s.IsCodexVideoReadBridgeEnabled(ctx, nil, apiKey) {
		return true
	}
	cacheKey := openAIVideoOptInCacheKey{
		sharedPool: s.cfg != nil && s.cfg.UsesSharedSimpleModePool(),
	}
	if apiKey.GroupID != nil && !cacheKey.sharedPool {
		cacheKey.groupID = *apiKey.GroupID
		cacheKey.hasGroup = true
	}
	return s.openaiVideoOptInCache.getOrLoad(cacheKey, func() (bool, bool) {
		baseCtx := context.Background()
		if ctx != nil {
			baseCtx = context.WithoutCancel(ctx)
		}
		loadCtx, cancel := context.WithTimeout(baseCtx, openAIVideoGroupOptInCacheTTL)
		defer cancel()
		accounts, err := s.listPersistentOpenAIVideoCandidates(loadCtx, apiKey.GroupID)
		if err != nil {
			return false, false
		}
		for i := range accounts {
			acc := &accounts[i]
			if !acc.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityCodexVideoRead) {
				continue
			}
			if s.IsOpenAIOAuthRoutedToPlugin(acc) {
				continue
			}
			if override := acc.CodexVideoReadBridgeOverride(); override != nil && *override {
				return true, true
			}
		}
		return false, true
	})
}
