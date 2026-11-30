//go:build unit

package service

import (
	"context"
	"net/http"
)

// Shared by unit tests that also compile on the RED baseline. Both
// production interfaces already exist on origin/main; the helper must not
// disappear when unrelated newly introduced feature tests use !red_old.
// Keep the historical unit-test call shape without a production-only unused wrapper.
func (r *videoRelayRoute) submitRequest(ctx context.Context, input VideoRelayRequest, task *VideoRelayTask) (*http.Request, error) {
	payload, err := BuildVideoRelaySubmitBody(input, task, VideoRelayReferenceArrays)
	if err != nil {
		return nil, err
	}
	return r.submitPreparedRequest(ctx, payload)
}

func videoPricingFixture(models ...string) VideoPricingPreviewRequest {
	return VideoPricingPreviewRequest{
		BaseURL: "https://pricing.example.test/deployment/v1", ConversionFactor: "2", Models: models,
		OpenAIVideos: map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "default_seconds": 5, "max_seconds": 10},
	}
}
