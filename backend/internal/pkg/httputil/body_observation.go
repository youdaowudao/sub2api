package httputil

import (
	"context"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/pkg/requestobservation"
)

// RecordBodyObservationFailure uses the allocation-time rejection snapshot;
// it never estimates the failed request's usage from a later global sample.
func RecordBodyObservationFailure(ctx context.Context, err error, phase string, limit int64) {
	o := requestobservation.From(ctx)
	if o == nil {
		return
	}
	var rejection *BodyMemoryBudgetRejection
	if errors.Is(err, ErrRequestBodyMemoryBudget) {
		o.Update(func(v *requestobservation.Snapshot) {
			v.FailureKind = "memory_budget"
			v.FailurePhase = phase
			if errors.As(err, &rejection) {
				v.Memory = &requestobservation.MemoryFailure{
					Requested: rejection.Requested, TotalUsed: rejection.TotalUsed, TotalLimit: rejection.TotalLimit,
					TotalExceeded: rejection.TotalExceeded, WSExceeded: rejection.WSExceeded,
					ConnectionExceeded: rejection.ConnectionExceeded, UserExceeded: rejection.UserExceeded,
				}
				if rejection.WS {
					v.Memory.WSUsed = &rejection.WSUsed
					v.Memory.WSLimit = &rejection.WSLimit
					v.Memory.ConnectionUsed = &rejection.ConnectionUsed
					v.Memory.ConnectionLimit = &rejection.ConnectionLimit
				}
				if rejection.HasUser {
					v.Memory.UserUsed = &rejection.UserWSUsed
					v.Memory.UserLimit = &rejection.UserWSLimit
				}
			}
		})
	} else if limit > 0 {
		o.Update(func(v *requestobservation.Snapshot) {
			v.FailureKind = "message_size"
			v.FailurePhase = phase
			v.ReadLimit = &limit
		})
	}
}
