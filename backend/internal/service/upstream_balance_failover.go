package service

import "time"

// UpstreamBalanceExhaustedReason distinguishes the wallet decision from
// existing health penalties and request-scoped retry decisions. A pause may
// fail to persist, but the selected account is still excluded for this request.
const UpstreamBalanceExhaustedReason GatewayFailureReason = "upstream_balance_exhausted"

func markUpstreamBalanceFailover(err *UpstreamFailoverError, paused bool) *UpstreamFailoverError {
	if err != nil && paused {
		err.Reason = UpstreamBalanceExhaustedReason
		err.RetryableOnSameAccount = false
		err.RequestScopedTransient = false
		err.SameAccountRetryDelay = 0
		err.SameAccountRetryDeadline = time.Time{}
		err.SameAccountRetryMax = 0
	}
	return err
}
