package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

type userAccountBlockCache struct {
	rdb           *redis.Client
	sharedWorkers bool
}

func NewUserAccountBlockCache(rdb *redis.Client) service.UserAccountBlockCache {
	return &userAccountBlockCache{rdb: rdb, sharedWorkers: os.Getenv("SUB2API_WORKER") == "1"}
}

const userAccountBlockHash = "user_account_blocks"
const userAccountBlockRevisionKey = "user_account_blocks:revision"

// Advance the revision before mutating the hash. Redis scripts do not roll
// back a successful command on a later error; this order ensures even a
// failed mutation cannot leave changed records under an outdated revision.
var setUserAccountBlockRevision = redis.NewScript(`
redis.call('SET', KEYS[2], redis.sha1hex((redis.call('GET', KEYS[2]) or '') .. ARGV[4]))
return redis.call('HSETEX', KEYS[1], 'EXAT', ARGV[1], 'FIELDS', 1, ARGV[2], ARGV[3])`)
var deleteUserAccountBlockRevision = redis.NewScript(`
redis.call('SET', KEYS[2], redis.sha1hex((redis.call('GET', KEYS[2]) or '') .. ARGV[2]))
return redis.call('HDEL', KEYS[1], ARGV[1])`)
var userAccountBlockSnapshotScript = redis.NewScript(`
local revision = redis.call('GET', KEYS[2])
if not revision then
  revision = ARGV[1]
  redis.call('SET', KEYS[2], revision)
end
return {revision, redis.call('HGETALL', KEYS[1])}`)

type userAccountBlockValue struct {
	CreatedAt int64 `json:"created_at"`
	ExpiresAt int64 `json:"expires_at"`
}

func userAccountBlockField(userID, accountID int64) string {
	return fmt.Sprintf("%d:%d", userID, accountID)
}

func (c *userAccountBlockCache) SetUserAccountBlock(ctx context.Context, record service.UserAccountBlockRecord) error {
	payload, err := json.Marshal(userAccountBlockValue{CreatedAt: record.CreatedAt, ExpiresAt: record.ExpiresAt})
	if err != nil {
		return err
	}
	var result int64
	if c.sharedWorkers {
		result, err = setUserAccountBlockRevision.Run(ctx, c.rdb, []string{userAccountBlockHash, userAccountBlockRevisionKey}, record.ExpiresAt, userAccountBlockField(record.UserID, record.AccountID), string(payload), uuid.NewString()).Int64()
	} else {
		result, err = c.rdb.HSetEXWithArgs(ctx, userAccountBlockHash, &redis.HSetEXOptions{
			ExpirationType: redis.HSetEXExpirationEXAT, ExpirationVal: record.ExpiresAt,
		}, userAccountBlockField(record.UserID, record.AccountID), string(payload)).Result()
	}
	if err != nil {
		return err
	}
	if result != 1 {
		return fmt.Errorf("redis did not confirm user account block write: %d", result)
	}
	return nil
}

func (c *userAccountBlockCache) DeleteUserAccountBlock(ctx context.Context, userID, accountID int64) error {
	if c.sharedWorkers {
		return deleteUserAccountBlockRevision.Run(ctx, c.rdb, []string{userAccountBlockHash, userAccountBlockRevisionKey}, userAccountBlockField(userID, accountID), uuid.NewString()).Err()
	}
	return c.rdb.HDel(ctx, userAccountBlockHash, userAccountBlockField(userID, accountID)).Err()
}

func (c *userAccountBlockCache) UserAccountBlockRevision(ctx context.Context) (string, error) {
	value, err := c.rdb.Get(ctx, userAccountBlockRevisionKey).Result()
	if err == redis.Nil {
		return "", nil
	}
	return value, err
}

func (c *userAccountBlockCache) UserAccountBlockSnapshot(ctx context.Context) (string, []service.UserAccountBlockRecord, error) {
	result, err := userAccountBlockSnapshotScript.Run(ctx, c.rdb, []string{userAccountBlockHash, userAccountBlockRevisionKey}, uuid.NewString()).Slice()
	if err != nil {
		return "", nil, err
	}
	if len(result) != 2 {
		return "", nil, fmt.Errorf("invalid user account block snapshot")
	}
	revision, ok := result[0].(string)
	fields, fieldsOK := result[1].([]any)
	if !ok || revision == "" || !fieldsOK || len(fields)%2 != 0 {
		return "", nil, fmt.Errorf("invalid user account block snapshot")
	}
	records := make(map[string]string, len(fields)/2)
	for i := 0; i < len(fields); i += 2 {
		field, fieldOK := fields[i].(string)
		value, valueOK := fields[i+1].(string)
		if !fieldOK || !valueOK {
			return "", nil, fmt.Errorf("invalid user account block snapshot entry")
		}
		records[field] = value
	}
	return revision, parseUserAccountBlockRecords(records), nil
}

func (c *userAccountBlockCache) ListUserAccountBlocks(ctx context.Context) ([]service.UserAccountBlockRecord, error) {
	fields, err := c.rdb.HGetAll(ctx, userAccountBlockHash).Result()
	if err != nil {
		return nil, err
	}
	return parseUserAccountBlockRecords(fields), nil
}

func parseUserAccountBlockRecords(fields map[string]string) []service.UserAccountBlockRecord {
	records := make([]service.UserAccountBlockRecord, 0, len(fields))
	for field, payload := range fields {
		user, account, ok := strings.Cut(field, ":")
		if !ok {
			continue
		}
		userID, userErr := strconv.ParseInt(user, 10, 64)
		accountID, accountErr := strconv.ParseInt(account, 10, 64)
		if userErr != nil || accountErr != nil || userID <= 0 || accountID <= 0 {
			continue
		}
		var value userAccountBlockValue
		if err := json.Unmarshal([]byte(payload), &value); err != nil || value.CreatedAt <= 0 || value.ExpiresAt <= value.CreatedAt {
			continue
		}
		records = append(records, service.UserAccountBlockRecord{
			UserID: userID, AccountID: accountID, CreatedAt: value.CreatedAt, ExpiresAt: value.ExpiresAt,
		})
	}
	return records
}
