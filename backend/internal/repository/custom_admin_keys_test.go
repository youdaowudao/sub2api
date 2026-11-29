//go:build unit

package repository

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestScopedAdminKeyRepositoryRotationAndRevocation(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	repo := NewScopedAdminKeyRepository(db)
	now := time.Now().UTC()
	ctx := context.Background()
	mock.ExpectQuery(`UPDATE scoped_admin_api_keys SET key_hash=\$2,updated_at=GREATEST`).WithArgs("id", "hash", now, "old-hash").WillReturnRows(scopedKeyMockRows(now, "hash", true))
	item := &service.ScopedAdminKey{ID: "id", Hash: "hash", UpdatedAt: now}
	rotator, ok := any(repo).(interface {
		RotateScopedAdminKeyHash(context.Context, *service.ScopedAdminKey, string) error
	})
	require.True(t, ok, "rotation must return the committed current item")
	require.NoError(t, rotator.RotateScopedAdminKeyHash(ctx, item, "old-hash"))
	require.Equal(t, now, item.UpdatedAt)
	mock.ExpectExec(`UPDATE scoped_admin_api_keys SET revoked_at=\$2,enabled=false,updated_at=\$2 WHERE id=\$1 AND revoked_at IS NULL`).WithArgs("id", now).WillReturnResult(sqlmock.NewResult(0, 0))
	require.ErrorIs(t, repo.RevokeScopedAdminKey(ctx, "id", now), service.ErrScopedAdminKeyNotFound)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestScopedAdminKeyTouchUsesCASAgainstRotationAndRevocation(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	repo := NewScopedAdminKeyRepository(db)
	now := time.Now().UTC()
	mock.ExpectExec(`UPDATE scoped_admin_api_keys SET last_used_at=\$5,last_used_ip=\$4 WHERE id=\$1 AND key_hash=\$2 AND updated_at=\$3 AND revoked_at IS NULL AND enabled=true AND \(expires_at IS NULL OR expires_at>\$5\) AND \(enabled_until IS NULL OR enabled_until>\$5\)`).
		WithArgs("id", "observed-hash", now.Add(-time.Minute), "192.0.2.1", now).
		WillReturnResult(sqlmock.NewResult(0, 0))
	require.ErrorIs(t, repo.TouchScopedAdminKey(context.Background(), "id", "observed-hash", now.Add(-time.Minute), "192.0.2.1", now), service.ErrScopedAdminKeyNotFound)
	require.NoError(t, mock.ExpectationsWereMet())
}
func TestScopedAdminKeyRepositoryEditDoesNotRestoreOldHash(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	repo := NewScopedAdminKeyRepository(db)
	k := &service.ScopedAdminKey{ID: "id", Hash: "旧摘要", ScopedAdminKeyInput: service.ScopedAdminKeyInput{Name: "更新", AllowedIPs: []string{}}, UpdatedAt: time.Now().UTC()}
	mock.ExpectQuery(`UPDATE scoped_admin_api_keys SET name=\$2,description=\$3,enabled=\$4,expires_at=\$5,allowed_ips=\$6,policy=\$7,updated_at=GREATEST`).WithArgs(k.ID, k.Name, k.Description, k.Enabled, k.ExpiresAt, "[]", sqlmock.AnyArg(), k.UpdatedAt, k.ExpectedUpdatedAt).WillReturnRows(scopedKeyMockRows(k.UpdatedAt, "current-hash", false))
	require.NoError(t, repo.UpdateScopedAdminKey(context.Background(), k))
	require.NoError(t, mock.ExpectationsWereMet())
}

func scopedKeyMockRows(now time.Time, hash string, enabled bool) *sqlmock.Rows {
	return sqlmock.NewRows(strings.Split(scopedAdminKeyColumns, ",")).AddRow("id", "example", "", "prefix", hash, enabled, nil, nil, "[]", "{}", int64(1), now, now, nil, "", nil)
}
