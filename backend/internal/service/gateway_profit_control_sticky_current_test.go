//go:build unit && !red_old

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGatewayProfitControlledTentativeBindPreservesExistingBinding(t *testing.T) {
	const groupID int64 = 3
	const accountID int64 = 172
	cache := &sentinelMissGatewayCache{mockGatewayCacheForPlatform: &mockGatewayCacheForPlatform{sessionBindings: map[string]int64{"existing": accountID}}}
	svc := &GatewayService{cache: cache}
	group := groupID
	gate := &openAIProfitControlGate{groupID: groupID, platform: PlatformAnthropic, threshold: 0.5}
	ctx := context.WithValue(context.Background(), openAIProfitControlGateCtxKey{}, gate)
	bound, err := svc.BindStickySessionAfterProfitAdmissionStatus(ctx, &group, "existing", accountID)
	require.NoError(t, err)
	require.False(t, bound, "the same account may have been bound by another request after selection")
	require.Equal(t, accountID, cache.sessionBindings["existing"])
	bound, err = svc.BindStickySessionAfterProfitAdmissionStatus(ctx, &group, "missing", accountID)
	require.NoError(t, err)
	require.True(t, bound)
	require.Equal(t, accountID, cache.sessionBindings["missing"])
}
