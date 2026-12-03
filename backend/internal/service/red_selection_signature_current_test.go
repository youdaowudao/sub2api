//go:build unit && !red_old

package service

import "context"

// The old RED side uses the original selection signatures. The normal test
// side forwards the same model and all other arguments to the current methods.
func redCompatGatewaySelectionResult(svc *GatewayService, ctx context.Context, account *Account, model string, acquired bool, release func(), plan *AccountWaitPlan) (*AccountSelectionResult, error) {
	return svc.newSelectionResult(ctx, account, model, acquired, release, plan)
}

func redCompatOpenAISelectionResult(svc *OpenAIGatewayService, ctx context.Context, account *Account, model string, acquired bool, release func(), plan *AccountWaitPlan) (*AccountSelectionResult, error) {
	return svc.newSelectionResult(ctx, account, model, acquired, release, plan)
}

func redCompatOpenAIHydrateSelectedAccount(svc *OpenAIGatewayService, ctx context.Context, account *Account, model string) (*Account, error) {
	return svc.hydrateSelectedAccount(ctx, account, model)
}

func redCompatOpenAIAcquiredSelectionResult(svc *OpenAIGatewayService, ctx context.Context, account *Account, model string, release func()) (*AccountSelectionResult, error) {
	return svc.newAcquiredSelectionResult(ctx, account, model, release)
}
