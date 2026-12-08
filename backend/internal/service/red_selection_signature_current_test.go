//go:build unit && !red_old

package service

import "context"

// The current main baseline and normal tests share these selection signatures.
// Forward the model on both RED and normal unit-test sides.
func redCompatGatewaySelectionResult(svc *GatewayService, ctx context.Context, account *Account, model string, acquired bool, release func(), plan *AccountWaitPlan) (*AccountSelectionResult, error) {
	return svc.newSelectionResult(ctx, nil, account, model, acquired, release, plan)
}

func redCompatOpenAISelectionResult(svc *OpenAIGatewayService, ctx context.Context, account *Account, model string, acquired bool, release func(), plan *AccountWaitPlan) (*AccountSelectionResult, error) {
	return svc.newSelectionResult(ctx, nil, account, model, acquired, release, plan)
}

func redCompatOpenAIHydrateSelectedAccount(svc *OpenAIGatewayService, ctx context.Context, account *Account, model string) (*Account, error) {
	return svc.hydrateSelectedAccount(ctx, nil, account, model)
}

func redCompatOpenAIAcquiredSelectionResult(svc *OpenAIGatewayService, ctx context.Context, account *Account, model string, release func()) (*AccountSelectionResult, error) {
	return svc.newAcquiredSelectionResult(ctx, nil, account, model, release)
}
