//go:build unit && !red_old

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

type registrationActivityRetentionStub struct {
	AuditLogRepository
	calls int
}

func (s *registrationActivityRetentionStub) DeleteExpiredRegistrationActivity(context.Context) error {
	s.calls++
	return nil
}

func TestRegistrationActivityRetentionIndependentOfAuditRetention(t *testing.T) {
	repo := &registrationActivityRetentionStub{}
	svc := NewAuditLogService(repo, nil) // no audit retention configuration = permanent audit retention
	svc.runRetentionOnce()
	require.Equal(t, 1, repo.calls)
}
