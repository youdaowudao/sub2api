//go:build integration && !red_old

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestImageStorageSettingRejectsStaleRevision(t *testing.T) {
	ctx := context.Background()
	tx := testEntTx(t)
	repo := NewSettingRepository(tx.Client()).(*settingRepository)
	const key = "image_storage_config"
	require.NoError(t, repo.Delete(ctx, key))

	original := time.Now().UTC().Truncate(time.Microsecond)
	updated, err := repo.CompareAndSetImageStorageConfig(ctx, nil, original, `{"enabled":false}`)
	require.NoError(t, err)
	require.True(t, updated)
	row, err := repo.Get(ctx, key)
	require.NoError(t, err)
	require.True(t, row.UpdatedAt.Equal(original))

	next := original.Add(time.Microsecond)
	const saved = `{"enabled":true,"image_storage_mode":"local"}`
	updated, err = repo.CompareAndSetImageStorageConfig(ctx, &row.UpdatedAt, next, saved)
	require.NoError(t, err)
	require.True(t, updated)
	updated, err = repo.CompareAndSetImageStorageConfig(ctx, &row.UpdatedAt, next, `{"enabled":false}`)
	require.NoError(t, err)
	require.False(t, updated)
	updated, err = repo.CompareAndSetImageStorageConfig(ctx, nil, next, `{"enabled":false}`)
	require.NoError(t, err)
	require.False(t, updated)
	row, err = repo.Get(ctx, key)
	require.NoError(t, err)
	require.True(t, row.UpdatedAt.Equal(next))
	require.Equal(t, saved, row.Value)
}
