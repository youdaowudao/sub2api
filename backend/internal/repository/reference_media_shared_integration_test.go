//go:build integration

package repository

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// RED uses the original repository entry and no new production symbols. Local
// images and disabled finished-video storage do not disable the shared S3 target.
func TestReferenceMediaSharedStorageConnection(t *testing.T) {
	ctx := context.Background()
	_, err := integrationDB.ExecContext(ctx, `INSERT INTO settings(key,value,updated_at) VALUES
('image_storage_config','{"enabled":true,"video_storage_enabled":false,"image_storage_mode":"local","endpoint":"https://synthetic.r2.cloudflarestorage.com","region":"auto","bucket":"fixture-media","prefix":"shared/","access_key_id":"synthetic","secret_access_key":"fixture:synthetic","force_path_style":true}',NOW()),
('reference_media_config','{"enabled":true}',NOW())
ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value,updated_at=NOW()`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(ctx, `DELETE FROM settings WHERE key IN ('image_storage_config','reference_media_config')`)
		require.NoError(t, err)
	})
	cfg, err := NewReferenceMediaRepository(integrationDB).ReadConfig(ctx)
	require.NoError(t, err)
	require.True(t, cfg.Enabled)
	require.Equal(t, "fixture-media", cfg.Bucket)
	require.Equal(t, "shared/videos", cfg.Prefix)
	require.Equal(t, "https://synthetic.r2.cloudflarestorage.com", cfg.Endpoint)
	require.Equal(t, "fixture:synthetic", cfg.SecretAccessKey)
}
