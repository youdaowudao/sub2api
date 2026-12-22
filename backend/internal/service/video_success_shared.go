package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service/videostats"
	"github.com/google/uuid"
)

// Cache only the normalized public statistics and a non-sensitive legacy feed
// refresh marker. Legacy feed lookup IDs can depend on upstream credentials;
// they and the raw feed are deliberately kept in the original local memory.
type VideoSuccessCache interface {
	ReadVideoSuccessResults(context.Context, string) (map[string]string, error)
	WriteVideoSuccessResult(context.Context, string, string, string, time.Duration, bool) error
}

type videoSuccessFeedMarker struct {
	Token   string `json:"token"`
	Success bool   `json:"success"`
}

type sharedVideoStatsResult struct {
	At      time.Time                    `json:"at"`
	Expires time.Time                    `json:"expires"`
	Reason  string                       `json:"reason,omitempty"`
	Status  int                          `json:"status,omitempty"`
	Models  map[string]videostats.Result `json:"models,omitempty"`
}

const videoSuccessResultsTTL = 48 * time.Hour // exceeds the longest existing daily collection period

func videoSuccessRevisionKey(revision time.Time) string {
	return strconv.FormatInt(revision.UnixMicro(), 10)
}
func videoSuccessSiteField(index int) string { return "site:" + strconv.Itoa(index) }

func (s *SettingService) readSharedVideoSuccessResults(ctx context.Context, state videoSuccessSnapshot) videoSuccessSnapshot {
	// Only a successfully read shared result/marker confirms automatic data.
	// The authoritative config and valid manual fallback remain available.
	localFeed := state.feed
	state.feed, state.sites, state.sharedFeedMarker = nil, nil, nil
	if s.videoSuccess.cache == nil || state.revision.IsZero() {
		return state
	}
	values, err := s.videoSuccess.cache.ReadVideoSuccessResults(ctx, videoSuccessRevisionKey(state.revision))
	if err != nil {
		return state
	}
	if state.config.URL != "" {
		var marker videoSuccessFeedMarker
		if json.Unmarshal([]byte(values["feed_refresh"]), &marker) == nil && marker.Token != "" {
			state.sharedFeedMarker = &marker
			if marker.Token == state.feedMarker && marker.Success {
				state.feed = localFeed
			}
		}
		return state
	}
	state.sites = make(map[string]videoStatsResult)
	for i, site := range state.config.Sites {
		var result sharedVideoStatsResult
		if json.Unmarshal([]byte(values[videoSuccessSiteField(i)]), &result) == nil && !result.At.IsZero() {
			state.sites[site.Host] = videoStatsResult{at: result.At, expires: result.Expires, reason: result.Reason, status: result.Status, models: result.Models}
		}
	}
	return state
}

func (s *OpenAIGatewayService) videoSuccessRequestSnapshot(ctx context.Context) videoSuccessSnapshot {
	if state, ok := ctx.Value(videoSuccessRequestSnapshotKey{}).(videoSuccessSnapshot); ok {
		return state
	}
	return s.readVideoSuccessCatalogSnapshot(ctx)
}

// A worker which did not run the legacy fetch can lazily fetch its own copy
// once for a successful shared refresh marker. A failed marker clears the
// result just as a local failed refresh did. No credential-derived key leaves
// the original in-memory lookup.
func (s *OpenAIGatewayService) readVideoSuccessCatalogSnapshot(ctx context.Context) videoSuccessSnapshot {
	settings := s.settingService
	state := settings.readVideoSuccessSnapshot(ctx)
	marker := state.sharedFeedMarker
	if marker == nil || state.config.URL == "" || state.feedMarker == marker.Token {
		return state
	}
	v := &settings.videoSuccess
	v.refreshing.Lock()
	defer v.refreshing.Unlock()
	current := v.current.Load()
	if current == nil || !current.revision.Equal(state.revision) {
		return videoSuccessSnapshot{unavailable: true}
	}
	if current.feedMarker != state.feedMarker {
		// A local refresh completed while this request waited for the lock.
		// Use the latest shared marker instead of reverting its result.
		state = settings.readVideoSuccessSnapshot(ctx)
		marker = state.sharedFeedMarker
		current = v.current.Load()
		if marker == nil || current == nil || !current.revision.Equal(state.revision) {
			return state
		}
	}
	if current.feedMarker == marker.Token {
		return *current
	}
	var feed map[string][]VideoSuccessRecord
	if marker.Success {
		feed = s.fetchVideoSuccess(ctx, state.config.URL)
	}
	if ctx.Err() != nil {
		return videoSuccessSnapshot{unavailable: true}
	}
	fresh := settings.readVideoSuccessConfig(ctx)
	if fresh.unavailable || !fresh.revision.Equal(state.revision) {
		return videoSuccessSnapshot{unavailable: true}
	}
	next := *current
	next.feed, next.feedMarker = feed, marker.Token
	if !v.current.CompareAndSwap(current, &next) {
		return videoSuccessSnapshot{unavailable: true}
	}
	return next
}

func (s *SettingService) storeVideoSuccessResult(ctx context.Context, revision time.Time, field string, value any) error {
	if s.videoSuccess.cache == nil || revision.IsZero() {
		return errVideoSuccessRead
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return s.videoSuccess.cache.WriteVideoSuccessResult(ctx, videoSuccessRevisionKey(revision), field, string(raw), videoSuccessResultsTTL, false)
}

// Capture only already-published normalized results for unchanged sources
// before the conditional setting write. Never copy a result which arrives
// after the new configuration commits, or overwrite a new-generation refresh.
func (s *SettingService) matchingSharedVideoResults(ctx context.Context, old videoSuccessSnapshot, next videoSuccessStored) map[string]string {
	if s.videoSuccess.cache == nil || old.revision.IsZero() || old.unavailable {
		return nil
	}
	fields := make(map[string]string)
	if old.config.URL != "" && old.config.URL == next.URL {
		fields["feed_refresh"] = "feed_refresh"
	}
	for i, site := range next.Sites {
		if j := slices.Index(old.config.Sites, site); j >= 0 {
			fields[videoSuccessSiteField(j)] = videoSuccessSiteField(i)
		}
	}
	if len(fields) == 0 {
		return nil
	}
	previous, err := s.videoSuccess.cache.ReadVideoSuccessResults(ctx, videoSuccessRevisionKey(old.revision))
	if err != nil {
		return nil
	}
	results := make(map[string]string, len(fields))
	for from, to := range fields {
		if value, ok := previous[from]; ok {
			results[to] = value
		}
	}
	return results
}

var errVideoSuccessSlotClaimed = errors.New("video statistics scheduled slot already claimed")
var errVideoSuccessScheduleRetry = errors.New("video statistics scheduled admission temporarily unavailable")

type videoSuccessScheduleSlot struct {
	at  time.Time
	end time.Time
}

func legacyVideoSuccessSlot(at time.Time) videoSuccessScheduleSlot {
	start := at.Truncate(videoSuccessInterval)
	return videoSuccessScheduleSlot{at: start, end: start.Add(videoSuccessInterval)}
}

// A scheduled collection claims its actual fixed slot, not a rolling lock
// which could suppress the next slot after a late collection. A busy manual
// refresh is distinguishable from a scheduled slot already claimed by a peer.
func (s *SettingService) acquireVideoSuccessRefresh(ctx context.Context, state *videoSuccessSnapshot, slot *videoSuccessScheduleSlot, source string) (func(), error) {
	if !s.sharedWorkers {
		return func() {}, nil
	}
	cache := s.videoSuccess.leaderLock
	if cache == nil || state.revision.IsZero() {
		if slot != nil {
			return nil, errVideoSuccessScheduleRetry
		}
		return nil, errVideoSuccessRead
	}
	if slot != nil && !time.Now().Before(slot.end) {
		return nil, errVideoSuccessSlotClaimed
	}
	owner := uuid.NewString()
	key := "video_success:refresh"
	lockCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	ok, err := cache.TryAcquireLeaderLock(lockCtx, key, owner, time.Minute)
	if err != nil {
		if slot != nil {
			return nil, errVideoSuccessScheduleRetry
		}
		return nil, errVideoSuccessRead
	}
	if !ok {
		return nil, errVideoSuccessBusy
	}
	release := func() {
		releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_ = cache.ReleaseLeaderLock(releaseCtx, key, owner)
	}
	if slot != nil {
		ttl := time.Until(slot.end)
		if ttl <= 0 {
			release()
			return nil, errVideoSuccessSlotClaimed
		}
		claim := fmt.Sprintf("video_success:scheduled:%s:%d", source, slot.at.Unix())
		ok, err = cache.TryAcquireLeaderLock(lockCtx, claim, owner, ttl)
		if err != nil || !ok {
			release()
			if err != nil {
				return nil, errVideoSuccessScheduleRetry
			}
			return nil, errVideoSuccessSlotClaimed
		}
	}
	return release, nil
}
