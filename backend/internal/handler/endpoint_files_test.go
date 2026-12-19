//go:build unit && !red_old

package handler

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestNormalizeInboundEndpointFiles(t *testing.T) {
	for _, path := range []string{
		"/v1/files",
		"/v1/files/file-aabbccddeeff001122334455",
		"/files",
		"/files/file-aabbccddeeff001122334455",
	} {
		t.Run(path, func(t *testing.T) {
			require.Equal(t, EndpointFiles, NormalizeInboundEndpoint(path))
		})
	}
}

func TestDeriveUpstreamEndpointFiles(t *testing.T) {
	require.Equal(t, EndpointFiles, DeriveUpstreamEndpoint(EndpointFiles, "/v1/files/file-123", service.PlatformOpenAI))
}
