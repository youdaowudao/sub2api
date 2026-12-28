//go:build unit && !red_old

package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestEnterpriseTransferRejectsResetForOldAccount(t *testing.T) {
	ctx := context.Background()
	const token = "reset-fixture"
	now := time.Now()
	cache := &resetTokenCacheStub{stored: &PasswordResetTokenData{UserID: 11, Token: hashPasswordResetToken(token), CreatedAt: now}}
	svc := NewEmailService(nil, cache)
	member := &User{ID: 22, CreatedAt: now.Add(time.Minute)}
	require.ErrorIs(t, svc.consumePasswordResetToken(ctx, "a@b.c", token, member), ErrInvalidResetToken)
	cache.stored.UserID = 0
	require.ErrorIs(t, svc.consumePasswordResetToken(ctx, "a@b.c", token, member), ErrInvalidResetToken)
	cache.stored.UserID = member.ID
	require.NoError(t, svc.consumePasswordResetToken(ctx, "a@b.c", token, member))
	require.ErrorIs(t, svc.consumePasswordResetToken(ctx, "a@b.c", token, member), ErrInvalidResetToken)
}
