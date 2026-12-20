//go:build !red_old

package repository

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestSchedulerImageCapabilityProjectionPreservesThreeStates(t *testing.T) {
	configured := map[string]any{"actual": map[string]any{"svg_from_image": true, "mask_8k": false}}
	projected := filterSchedulerExtra(map[string]any{service.AccountExtraGeminiImageCapabilities: configured})
	require.Equal(t, configured, projected[service.AccountExtraGeminiImageCapabilities])
	require.Equal(t, projected, filterSchedulerExtra(projected))
}
