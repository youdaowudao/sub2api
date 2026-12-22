package repository

import (
	"context"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
)

type videoSuccessCache struct{ rdb *redis.Client }

func NewVideoSuccessCache(rdb *redis.Client) service.VideoSuccessCache {
	return &videoSuccessCache{rdb: rdb}
}

func (c *videoSuccessCache) ReadVideoSuccessResults(ctx context.Context, revision string) (map[string]string, error) {
	return c.rdb.HGetAll(ctx, "video_success:results:"+revision).Result()
}

var writeVideoSuccessResultScript = redis.NewScript(`
if ARGV[4] == '1' then
  if redis.call('HSETNX', KEYS[1], ARGV[1], ARGV[2]) == 0 then return 0 end
else
  redis.call('HSET', KEYS[1], ARGV[1], ARGV[2])
end
local ttl=redis.call('PTTL', KEYS[1])
if ttl < tonumber(ARGV[3]) then redis.call('PEXPIRE', KEYS[1], ARGV[3]) end
return 1`)

func (c *videoSuccessCache) WriteVideoSuccessResult(ctx context.Context, revision, field, value string, ttl time.Duration, onlyIfAbsent bool) error {
	mode := 0
	if onlyIfAbsent {
		mode = 1
	}
	return writeVideoSuccessResultScript.Run(ctx, c.rdb, []string{"video_success:results:" + revision}, field, value, ttl.Milliseconds(), mode).Err()
}
