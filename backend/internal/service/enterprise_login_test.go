//go:build unit && !red_old

package service

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type enterpriseLoginFixture struct {
	TotpCache
	consumed atomic.Bool
	attempts atomic.Int32
}

func (f *enterpriseLoginFixture) GetVerifyAttempts(context.Context, int64) (int, error) {
	return 0, nil
}
func (f *enterpriseLoginFixture) IncrementVerifyAttempts(context.Context, int64) (int, error) {
	return int(f.attempts.Add(1)), nil
}
func (f *enterpriseLoginFixture) ClearVerifyAttempts(context.Context, int64) error { return nil }
func (f *enterpriseLoginFixture) ReserveEnterpriseEmail(context.Context, int64, time.Duration) (bool, error) {
	return true, nil
}
func (f *enterpriseLoginFixture) ConsumeEnterpriseVerification(context.Context, string) (bool, error) {
	return f.consumed.CompareAndSwap(false, true), nil
}

func TestEnterpriseLoginVerification(t *testing.T) {
	ctx := context.Background()
	cache := &enterpriseLoginFixture{}
	svc := &TotpService{cache: cache}
	user := &User{ID: 4, EnterpriseID: 2, Status: StatusActive, Email: "member@example.com", TokenVersion: 1}
	session := &TotpLoginSession{UserID: 4, Email: user.Email, TokenExpiry: time.Now().Add(time.Minute),
		Enterprise: &EnterpriseVerification{Purpose: EnterpriseLogin, Version: resolvedTokenVersion(user), EmailCode: "123456"}}
	verify := func(code, purpose string) error {
		return svc.VerifyEnterpriseSession(ctx, session, user, "fixture", code, purpose)
	}
	require.ErrorIs(t, verify("123456", EnterpriseChangeEmail), ErrEnterpriseVerificationExpired)
	require.ErrorIs(t, verify("654321", EnterpriseLogin), ErrEnterpriseVerificationFailed)
	user.TokenVersion++
	require.ErrorIs(t, verify("123456", EnterpriseLogin), ErrEnterpriseVerificationExpired)
	user.TokenVersion--
	session.Enterprise.LoginRequired = true
	require.ErrorIs(t, verify("123456", EnterpriseLogin), ErrEnterpriseVerificationExpired)
	user.EnterpriseLoginRequired = true
	user.TotpEnabled = true
	require.ErrorIs(t, verify("123456", EnterpriseLogin), ErrEnterpriseVerificationExpired)
	user.TotpEnabled = false
	cache.attempts.Store(maxTotpAttempts)
	require.ErrorIs(t, verify("123456", EnterpriseLogin), ErrTotpTooManyAttempts)
	cache.attempts.Store(0)
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() { results <- verify("123456", EnterpriseLogin) }()
	}
	first, second := <-results, <-results
	if first != nil {
		first, second = second, first
	}
	require.NoError(t, first)
	require.ErrorIs(t, second, ErrEnterpriseVerificationExpired)
	proof := WithEnterpriseLoginProof(ctx, user)
	require.True(t, hasEnterpriseLoginProof(proof, user))
	user.TokenVersion++
	require.False(t, hasEnterpriseLoginProof(proof, user))
}
