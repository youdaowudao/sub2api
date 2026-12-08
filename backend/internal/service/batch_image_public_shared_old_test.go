//go:build unit && red_old

package service

import (
	"context"
)

func (r *publicBatchImageAccountRepo) ListSchedulableUngroupedByPlatform(_ context.Context, platform string) ([]Account, error) {
	var accounts []Account
	for _, acc := range r.accounts {
		if acc.Platform == platform && openAIStickyAccountMatchesGroup(&acc, nil) {
			accounts = append(accounts, acc)
		}
	}
	return accounts, nil
}
