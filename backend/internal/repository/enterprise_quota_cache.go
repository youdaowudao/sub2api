package repository

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
)

var _ service.EnterpriseQuotaCache = (*billingCache)(nil)

func enterpriseQuotaKey(memberID int64) string {
	return "billing:enterprise_member:" + strconv.FormatInt(memberID, 10)
}

func (c *billingCache) EnterpriseAdmission(ctx context.Context, payerID, memberID int64) (*float64, string, error) {
	values, err := c.rdb.MGet(ctx, billingBalanceKey(payerID), enterpriseQuotaKey(memberID)).Result()
	if err != nil {
		return nil, "", err
	}
	var balance *float64
	if values[0] != nil {
		raw, ok := values[0].(string)
		if !ok {
			return nil, "", errors.New("invalid cached company balance")
		}
		amount, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return nil, "", err
		}
		balance = &amount
	}
	if values[1] == nil {
		return balance, "", nil
	}
	status, ok := values[1].(string)
	if !ok || status == "" {
		return nil, "", errors.New("invalid cached enterprise quota status")
	}
	return balance, status, nil
}

func (c *billingCache) ReserveEnterpriseQuota(ctx context.Context, memberID int64, token string, ttl time.Duration, saving bool) (bool, error) {
	key := enterpriseQuotaKey(memberID)
	if saving {
		// The company lock serializes saves. This supersedes any prior load.
		err := c.rdb.Set(ctx, key, token, ttl).Err()
		return err == nil, err
	}
	return c.rdb.SetNX(ctx, key, token, ttl).Result()
}

// A stale load or save must never publish over a newer decision. A charge
// crossing the limit while settings are being saved forces a fresh load.
var publishEnterpriseQuotaScript = redis.NewScript(`
local current = redis.call('GET', KEYS[1])
if current == ARGV[1] then
    redis.call('SET', KEYS[1], ARGV[2], 'PX', ARGV[3])
    return 1
end
if current == 'dirty:' .. ARGV[1] then
    redis.call('DEL', KEYS[1])
end
return 0
`)

func (c *billingCache) PublishEnterpriseQuota(ctx context.Context, memberID int64, token, state string, ttl time.Duration) (bool, error) {
	return publishEnterpriseQuotaScript.Run(ctx, c.rdb, []string{enterpriseQuotaKey(memberID)}, token, state, ttl.Milliseconds()).Bool()
}

var invalidateEnterpriseQuotaScript = redis.NewScript(`
if KEYS[2] then
    redis.call('DEL', KEYS[2])
end
local current = redis.call('GET', KEYS[1])
if not current then
    return 0
end
if string.sub(current, 1, 5) == 'save:' then
    redis.call('SET', KEYS[1], 'dirty:' .. current, 'KEEPTTL')
elseif (ARGV[1] ~= 'refund' and current == 'ok') or string.sub(current, 1, 5) == 'load:' or (ARGV[1] == 'refund' and current == 'over') then
    redis.call('DEL', KEYS[1])
end
return 1
`)

func (c *billingCache) InvalidateEnterpriseQuota(ctx context.Context, memberID int64) error {
	return invalidateEnterpriseQuotaScript.Run(ctx, c.rdb, []string{enterpriseQuotaKey(memberID)}).Err()
}

func (c *billingCache) InvalidateEnterpriseMedia(ctx context.Context, payerID, memberID int64, refund bool) error {
	mode := "reserve"
	if refund {
		mode = "refund"
	}
	return invalidateEnterpriseQuotaScript.Run(ctx, c.rdb, []string{enterpriseQuotaKey(memberID), billingBalanceKey(payerID)}, mode).Err()
}
