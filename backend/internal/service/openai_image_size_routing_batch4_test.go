//go:build !red_old

package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSelectAccountWithSchedulerForImages_UnspecifiedSizePrefersHealthyProxyOverQuarantinedUnrestricted(t *testing.T) {
	for _, mode := range openAIImageSizeSchedulerModes {
		t.Run(mode.name, func(t *testing.T) {
			quarantinedProxy := int64(71)
			healthyProxy := int64(72)
			unrestricted := newOpenAIImageSizeTestAccount(81121, 0)
			unrestricted.ProxyID = &quarantinedProxy
			highOnly := newOpenAIImageSizeTestAccount(81122, 9, "4K")
			highOnly.ProxyID = &healthyProxy
			svc := newOpenAIImageSizeSchedulerTestService(mode, []Account{unrestricted, highOnly}, nil, schedulerTestConcurrencyCache{})
			svc.openaiProxyStreamCircuit = newOpenAIProxyStreamCircuit(openAIProxyStreamCircuitSettings{
				failureThreshold: 1,
				failureWindow:    time.Minute,
				quarantineTTL:    10 * time.Minute,
				maxEntries:       16,
			})
			svc.openaiProxyStreamCircuit.recordFailure(circuitTestKey(unrestricted.ID, quarantinedProxy), time.Now())

			selection, err := selectOpenAIImageSizeTestAccount(t, svc, 93010, "", "")
			require.NoError(t, err)
			require.Equal(t, int64(81122), selection.Account.ID, "a restricted account on a healthy proxy beats the quarantine fail-open")

			svc.accountRepo = schedulerTestOpenAIAccountRepo{accounts: []Account{unrestricted}}
			selection, err = selectOpenAIImageSizeTestAccount(t, svc, 93010, "", "")
			require.NoError(t, err)
			require.Equal(t, int64(81121), selection.Account.ID, "fail-open still serves when nothing else can")
		})
	}
}
