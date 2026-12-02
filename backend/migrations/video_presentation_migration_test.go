package migrations

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestVideoPresentationMigration(t *testing.T) {
	content, err := FS.ReadFile("271_video_presentation.sql")
	require.NoError(t, err)
	sql := string(content)
	require.Contains(t, sql, "SET LOCAL lock_timeout = '5s';")
	require.Contains(t, sql, "ALTER TABLE groups ADD COLUMN IF NOT EXISTS video_presentation JSONB NULL;")
	require.NotContains(t, sql, "DEFAULT")
	require.NotContains(t, sql, "UPDATE ")
	require.NotContains(t, sql, "CREATE INDEX")
}
