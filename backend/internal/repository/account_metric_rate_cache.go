package repository

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/dgraph-io/ristretto"
	"golang.org/x/sync/singleflight"
)

const accountMetricRateTTL = 30 * time.Second
const accountMetricRateBudget = 8 * 1024 * 1024

// A repository-local snapshot of statistics, not account data. Initialization is
// restricted to the administrative rate-sort path.
type accountMetricRateRead struct {
	stats      map[int64]usagestats.CacheHitRateItem
	aggregated bool
}

type accountMetricRateCache struct {
	once   sync.Once
	cache  *ristretto.Cache
	flight singleflight.Group
}

func (r *accountRepository) CloseMetricRateCache() {
	// Only used for an idle short-lived repository.
	if r.metricRate != nil && r.metricRate.cache != nil {
		r.metricRate.cache.Close()
	}
}

func metricRateKey(start, end time.Time, groupID int64, ids []int64) string {
	sorted := slices.Clone(ids)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)
	hash := sha256.New()
	var buf [8]byte
	for _, n := range []int64{start.Unix(), int64(start.Nanosecond()), end.Unix(), int64(end.Nanosecond()), groupID} {
		binary.BigEndian.PutUint64(buf[:], uint64(n))
		_, _ = hash.Write(buf[:])
	}
	for _, id := range sorted {
		binary.BigEndian.PutUint64(buf[:], uint64(id))
		_, _ = hash.Write(buf[:])
	}
	return string(hash.Sum(nil))
}

func (r *accountRepository) cacheRateForMetricSort(ctx context.Context, start, end time.Time, groupID int64, ids []int64, force bool) (map[int64]usagestats.CacheHitRateItem, error) {
	read := func() (map[int64]usagestats.CacheHitRateItem, error) {
		items, err := readCacheHitRateStats(ctx, r.sql, UsageLogFilters{StartTime: &start, EndTime: &end, GroupID: groupID}, "account", ids)
		if err != nil {
			return nil, err
		}
		result := make(map[int64]usagestats.CacheHitRateItem, len(items))
		for _, item := range items {
			item.Name, item.Platform = "", ""
			result[item.ID] = item
		}
		return result, nil
	}
	state := r.metricRate
	if state == nil {
		return read()
	}
	state.once.Do(func() {
		state.cache, _ = ristretto.NewCache(&ristretto.Config{NumCounters: 10000, MaxCost: accountMetricRateBudget, BufferItems: 64})
	})
	if state.cache == nil {
		return read()
	}
	key := metricRateKey(start, end, groupID, ids)
	get := func() (map[int64]usagestats.CacheHitRateItem, bool) {
		cached, ok := state.cache.Get(key)
		if !ok {
			return nil, false
		}
		rows, valid := cached.(map[int64]usagestats.CacheHitRateItem)
		return rows, valid
	}
	if !force {
		if result, ok := get(); ok {
			return result, nil
		}
	}
	// DoChan allows a cancelled waiter to leave without changing the snapshot.
	// The initiating read uses its ordinary request context and never caches errors.
	for {
		result := state.flight.DoChan(key, func() (any, error) {
			if !force {
				if cached, ok := get(); ok {
					return accountMetricRateRead{stats: cached}, nil
				}
			}
			rows, err := read()
			if err != nil {
				return nil, err
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			// Replace rather than update: rejected admission must not leave old data.
			state.cache.Del(key)
			state.cache.Wait()
			// Conservative estimate of snapshot/map entries, rate pointers and key.
			cost := int64(256+len(key)) + int64(len(rows))*192
			if cost <= accountMetricRateBudget && state.cache.SetWithTTL(key, rows, cost, accountMetricRateTTL) {
				state.cache.Wait()
			}
			return accountMetricRateRead{stats: rows, aggregated: true}, nil
		})
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case value := <-result:
			if value.Err != nil {
				return nil, value.Err
			}
			read, ok := value.Val.(accountMetricRateRead)
			if !ok {
				return nil, errors.New("invalid account metric rate snapshot")
			}
			if force && !read.aggregated {
				continue
			}
			return read.stats, nil
		}
	}
}
