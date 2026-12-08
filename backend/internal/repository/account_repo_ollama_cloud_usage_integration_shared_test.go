//go:build integration

package repository

import (
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// Shared fixtures stay visible in both normal tests and the old-source RED run.
func accountIDs(accounts []service.Account) []int64 {
	ids := make([]int64, len(accounts))
	for index := range accounts {
		ids[index] = accounts[index].ID
	}
	return ids
}
