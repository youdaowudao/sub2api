//go:build !red_old

package service

import (
	"context"
	"time"
)

func (m *opsRepoMock) LoadErrorRecordRecovery(context.Context, []int64, time.Time, time.Time) (map[int64]*OpsErrorRecovery, error) {
	return nil, nil
}
