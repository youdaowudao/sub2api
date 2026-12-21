//go:build unit && !red_old

package service

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSeedanceTaskFailureUsesActualSuccessfulHTTPStatus(t *testing.T) {
	for _, state := range []string{"failed", "expired", "running", "cancelled", "succeeded"} {
		upstream := &grokMediaContentUpstreamStub{response: grokMediaContentStatusResponse(`{"id":"fixture-task","status":"` + state + `","model":"fixture-model"}`)}
		upstream.response.StatusCode = 202
		svc := &OpenAIGatewayService{httpUpstream: upstream}
		c, w := grokMediaContentTestContext(http.MethodGet, "/api/v3/contents/generations/tasks/fixture-task", nil)
		var failure *NativeVideoFailure
		ctx := WithNativeVideoFailure(context.Background(), func(f *NativeVideoFailure) { failure = f })
		_, err := svc.ForwardSeedance(ctx, c, seedanceTestAccount(), SeedanceEndpointStatus, "seedance:fixture-task", nil)
		require.NoError(t, err)
		require.Equal(t, 202, w.Code)
		require.Len(t, upstream.requests, 1)
		if state == "failed" || state == "expired" {
			require.NotNil(t, failure)
			require.Equal(t, 202, failure.HTTPStatus)
			require.Equal(t, state, failure.State)
		} else {
			require.Nil(t, failure)
		}
	}
}
