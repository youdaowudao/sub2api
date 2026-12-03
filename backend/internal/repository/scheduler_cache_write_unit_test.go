//go:build unit

package repository

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

var errSchedulerCacheInjectedMGet = errors.New("injected scheduler cache mget failure")

// schedulerCacheMGetFailHook 让写前读取失败，用于覆盖 MGET 失败后的降级写入路径。
type schedulerCacheMGetFailHook struct {
	mu       sync.Mutex
	failures int
}

func (h *schedulerCacheMGetFailHook) DialHook(next redis.DialHook) redis.DialHook { return next }

func (h *schedulerCacheMGetFailHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if strings.EqualFold(cmd.Name(), "mget") {
			h.recordFailure()
			return errSchedulerCacheInjectedMGet
		}
		return next(ctx, cmd)
	}
}

func (h *schedulerCacheMGetFailHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		for _, cmd := range cmds {
			if strings.EqualFold(cmd.Name(), "mget") {
				h.recordFailure()
				return errSchedulerCacheInjectedMGet
			}
		}
		return next(ctx, cmds)
	}
}

func (h *schedulerCacheMGetFailHook) recordFailure() {
	h.mu.Lock()
	h.failures++
	h.mu.Unlock()
}

func (h *schedulerCacheMGetFailHook) failureCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.failures
}

func TestSchedulerCacheWriteAccountIDsSkipsUnchangedPayloads(t *testing.T) {
	ctx := context.Background()
	cache, _, recorder := newSchedulerCacheMemoUnit(t, defaultSchedulerSnapshotWriteChunkSize)
	accounts := []service.Account{
		memoTestAccount(901, "steady"),
		memoTestAccountOn(service.PlatformGemini, 902, "steady-gemini"),
	}

	ids, err := cache.writeAccountIDs(ctx, accounts)
	require.NoError(t, err)
	require.Equal(t, []int64{901, 902}, ids)
	firstAnthropic := memoRevision(t, cache, memoAnthropicRevisionKey)
	firstGemini := memoRevision(t, cache, schedulerAccountMetaRevisionKeyForPlatform(service.PlatformGemini))
	require.NotEmpty(t, firstAnthropic)

	recorder.reset()
	ids, err = cache.writeAccountIDs(ctx, accounts)
	require.NoError(t, err)
	require.Equal(t, []int64{901, 902}, ids, "unchanged accounts are still reported to the caller")
	// 记录器只保留命令名与首个参数：一次 MGET 覆盖整块旧载荷。
	require.Equal(t, []string{"mget " + schedulerAccountKey("901")}, recorder.recorded(),
		"unchanged payloads must not be rewritten")
	require.Equal(t, firstAnthropic, memoRevision(t, cache, memoAnthropicRevisionKey),
		"a stable payload must not advance its platform revision")
	require.Equal(t, firstGemini, memoRevision(t, cache, schedulerAccountMetaRevisionKeyForPlatform(service.PlatformGemini)))
	require.Empty(t, memoRevision(t, cache, schedulerAccountMetaRevisionKey), "a stable payload must not advance the global revision")
}

func TestSchedulerCacheWriteAccountIDsRewritesChangedPayloads(t *testing.T) {
	ctx := context.Background()
	cache, _, recorder := newSchedulerCacheMemoUnit(t, defaultSchedulerSnapshotWriteChunkSize)
	accounts := []service.Account{
		memoTestAccount(911, "steady"),
		memoTestAccount(912, "before"),
	}
	_, err := cache.writeAccountIDs(ctx, accounts)
	require.NoError(t, err)
	before := memoRevision(t, cache, memoAnthropicRevisionKey)

	changed := []service.Account{accounts[0], accounts[1]}
	changed[1].Name = "after"
	changed[1].Status = service.StatusDisabled
	changed[1].GroupIDs = []int64{77}
	recorder.reset()
	ids, err := cache.writeAccountIDs(ctx, changed)
	require.NoError(t, err)
	require.Equal(t, []int64{911, 912}, ids)
	require.Equal(t, []string{
		"mget " + schedulerAccountKey("911"),
		"set " + schedulerAccountKey("912"),
		"set " + schedulerAccountMetaKey("912"),
		"set " + memoAnthropicRevisionKey,
	}, recorder.recorded(), "only the changed account is rewritten; the revision shares the write batch")
	require.NotEqual(t, before, memoRevision(t, cache, memoAnthropicRevisionKey))

	cached, err := cache.GetAccount(ctx, 912)
	require.NoError(t, err)
	require.NotNil(t, cached)
	require.Equal(t, "after", cached.Name)
	require.Equal(t, service.StatusDisabled, cached.Status)
	require.Equal(t, []int64{77}, cached.GroupIDs)

	unchanged, err := cache.GetAccount(ctx, 911)
	require.NoError(t, err)
	require.NotNil(t, unchanged)
	require.Equal(t, "steady", unchanged.Name)
}

func TestSchedulerCacheWriteAccountIDsSkipsUnchangedChunks(t *testing.T) {
	ctx := context.Background()
	cache, _, recorder := newSchedulerCacheMemoUnit(t, 1)
	accounts := []service.Account{
		memoTestAccount(921, "a"),
		memoTestAccount(922, "b"),
	}
	_, err := cache.writeAccountIDs(ctx, accounts)
	require.NoError(t, err)

	changed := []service.Account{accounts[0], accounts[1]}
	changed[1].Name = "b2"
	recorder.reset()
	_, err = cache.writeAccountIDs(ctx, changed)
	require.NoError(t, err)
	require.Equal(t, []string{
		"mget " + schedulerAccountKey("921"),
		"mget " + schedulerAccountKey("922"),
		"set " + schedulerAccountKey("922"),
		"set " + schedulerAccountMetaKey("922"),
		"set " + memoAnthropicRevisionKey,
	}, recorder.recorded(), "unchanged chunks are read but not rewritten")
}

func TestSchedulerCacheWriteAccountIDsPlatformChangeAdvancesGlobalRevision(t *testing.T) {
	ctx := context.Background()
	cache, _, _ := newSchedulerCacheMemoUnit(t, defaultSchedulerSnapshotWriteChunkSize)
	moved := memoTestAccountOn(service.PlatformGemini, 931, "moved")
	_, err := cache.writeAccountIDs(ctx, []service.Account{moved})
	require.NoError(t, err)
	require.NotEmpty(t, memoRevision(t, cache, schedulerAccountMetaRevisionKeyForPlatform(service.PlatformGemini)))
	require.Empty(t, memoRevision(t, cache, schedulerAccountMetaRevisionKey))

	moved.Platform = service.PlatformAnthropic
	moved.Name = "moved-again"
	_, err = cache.writeAccountIDs(ctx, []service.Account{moved})
	require.NoError(t, err)
	require.NotEmpty(t, memoRevision(t, cache, schedulerAccountMetaRevisionKey),
		"a platform change must still advance the global revision")

	cached, err := cache.GetAccount(ctx, 931)
	require.NoError(t, err)
	require.NotNil(t, cached)
	require.Equal(t, service.PlatformAnthropic, cached.Platform)
	require.Equal(t, "moved-again", cached.Name)
}

func TestSchedulerCacheWriteAccountIDsFallsBackWhenPayloadReadFails(t *testing.T) {
	ctx := context.Background()
	cache, _, recorder := newSchedulerCacheMemoUnit(t, defaultSchedulerSnapshotWriteChunkSize)
	account := memoTestAccount(941, "initial")
	_, err := cache.writeAccountIDs(ctx, []service.Account{account})
	require.NoError(t, err)

	hook := &schedulerCacheMGetFailHook{}
	cache.rdb.AddHook(hook)

	recorder.reset()
	_, err = cache.writeAccountIDs(ctx, []service.Account{account})
	require.NoError(t, err, "a payload read failure must not fail the write")
	require.Positive(t, hook.failureCount())
	require.Equal(t, []string{
		"mget " + schedulerAccountKey("941"),
		"set " + schedulerAccountKey("941"),
		"set " + schedulerAccountMetaKey("941"),
		"set " + memoAnthropicRevisionKey,
	}, recorder.recorded(), "the fallback reads first, then rewrites the account unconditionally")

	account.Platform = service.PlatformGemini
	account.Name = "moved"
	recorder.reset()
	_, err = cache.writeAccountIDs(ctx, []service.Account{account})
	require.NoError(t, err)
	require.NotEmpty(t, memoRevision(t, cache, schedulerAccountMetaRevisionKey),
		"the fallback SET ... GET path still detects platform changes")

	cachedPayload, err := cache.rdb.Get(ctx, schedulerAccountKey("941")).Result()
	require.NoError(t, err)
	cached, err := decodeCachedAccount(cachedPayload)
	require.NoError(t, err)
	require.Equal(t, service.PlatformGemini, cached.Platform)
}

// Interleave another writer after the actual MGET has returned its old values.
type schedulerCacheAfterMGetHook struct {
	once  sync.Once
	after func()
}

func (h *schedulerCacheAfterMGetHook) DialHook(next redis.DialHook) redis.DialHook { return next }
func (h *schedulerCacheAfterMGetHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		err := next(ctx, cmd)
		if err == nil && cmd.Name() == "mget" {
			h.once.Do(h.after)
		}
		return err
	}
}
func (h *schedulerCacheAfterMGetHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		err := next(ctx, cmds)
		if err == nil {
			for _, cmd := range cmds {
				if cmd.Name() == "mget" {
					h.once.Do(h.after)
					break
				}
			}
		}
		return err
	}
}

func TestSchedulerCacheWriteAccountIDsPairsPayloadsAfterInterleavedUpdate(t *testing.T) {
	ctx := context.Background()
	cache, mr, _ := newSchedulerCacheMemoUnit(t, defaultSchedulerSnapshotWriteChunkSize)
	original := memoTestAccount(951, "original")
	require.NoError(t, cache.SetAccount(ctx, &original))

	changed := original
	notes := "only full payload changes"
	changed.Notes = &notes
	full, meta, err := marshalSchedulerCacheAccount(changed)
	require.NoError(t, err)
	_, originalMeta, err := marshalSchedulerCacheAccount(original)
	require.NoError(t, err)
	require.Equal(t, originalMeta, meta, "this update changes only the full payload before the read/write race")

	intervening := original
	intervening.Platform = service.PlatformGemini
	intervening.Status = service.StatusDisabled
	otherFull, otherMeta, err := marshalSchedulerCacheAccount(intervening)
	require.NoError(t, err)
	fired := false
	cache.rdb.AddHook(&schedulerCacheAfterMGetHook{after: func() {
		fired = true
		require.NoError(t, mr.Set(schedulerAccountKey("951"), string(otherFull)))
		require.NoError(t, mr.Set(schedulerAccountMetaKey("951"), string(otherMeta)))
	}})
	require.Empty(t, memoRevision(t, cache, schedulerAccountMetaRevisionKey))
	require.NoError(t, cache.SetAccount(ctx, &changed))
	require.True(t, fired, "intervening write must occur after the payload was read")

	gotFull, err := cache.rdb.Get(ctx, schedulerAccountKey("951")).Result()
	require.NoError(t, err)
	gotMeta, err := cache.rdb.Get(ctx, schedulerAccountMetaKey("951")).Result()
	require.NoError(t, err)
	require.Equal(t, string(full), gotFull)
	require.Equal(t, string(meta), gotMeta, "write both payloads, even if meta matched at read time")
	require.NotEmpty(t, memoRevision(t, cache, schedulerAccountMetaRevisionKey),
		"invalidate the platform actually overwritten by SET GET")
}

func TestSchedulerCacheWriteAccountIDsRepairsMissingPayloadPair(t *testing.T) {
	for _, missingMeta := range []bool{false, true} {
		ctx := context.Background()
		cache, mr, recorder := newSchedulerCacheMemoUnit(t, defaultSchedulerSnapshotWriteChunkSize)
		account := memoTestAccount(961, "paired")
		require.NoError(t, cache.SetAccount(ctx, &account))
		if missingMeta {
			mr.Del(schedulerAccountMetaKey("961"))
		} else {
			mr.Del(schedulerAccountKey("961"))
		}
		recorder.reset()
		require.NoError(t, cache.SetAccount(ctx, &account))
		require.Equal(t, []string{
			"mget " + schedulerAccountKey("961"),
			"set " + schedulerAccountKey("961"),
			"set " + schedulerAccountMetaKey("961"),
			"set " + memoAnthropicRevisionKey,
		}, recorder.recorded(), "missing payload rewrites the whole account pair")
	}
}

func TestSchedulerCacheWriteAccountIDsPreservesLastDuplicatePayload(t *testing.T) {
	for _, chunkSize := range []int{1, 2} {
		t.Run(strconv.Itoa(chunkSize), func(t *testing.T) {
			ctx := context.Background()
			cache, _, _ := newSchedulerCacheMemoUnit(t, chunkSize)
			original := memoTestAccount(971, "original")
			require.NoError(t, cache.SetAccount(ctx, &original))
			changed := original
			changed.Name = "temporary"
			changed.Platform = service.PlatformGemini
			ids, err := cache.writeAccountIDs(ctx, []service.Account{changed, original})
			require.NoError(t, err)
			require.Equal(t, []int64{971, 971}, ids)
			full, meta, err := marshalSchedulerCacheAccount(original)
			require.NoError(t, err)
			gotFull, err := cache.rdb.Get(ctx, schedulerAccountKey("971")).Result()
			require.NoError(t, err)
			gotMeta, err := cache.rdb.Get(ctx, schedulerAccountMetaKey("971")).Result()
			require.NoError(t, err)
			require.Equal(t, string(full), gotFull)
			require.Equal(t, string(meta), gotMeta, "the final duplicate must overwrite the earlier planned write")
		})
	}
}
