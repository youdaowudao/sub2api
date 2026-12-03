//go:build !red_old

package service

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestCodexResponseMetadataModelsETagIsTranslatedOverWebSocket(t *testing.T) {
	for _, tc := range []struct {
		name        string
		passthrough bool
		groupID     int64
	}{
		{name: "ctx_pool", passthrough: false, groupID: 96_011},
		{name: "passthrough", passthrough: true, groupID: 96_012},
	} {
		t.Run(tc.name, func(t *testing.T) {
			(&OpenAIGatewayService{}).RecordCodexModelsManifestETag(tc.groupID, &OpenAIModelsResponse{
				ETag:         `W/"gateway-manifest"`,
				upstreamETag: `W/"upstream-catalog"`,
			})
			events := runCodexMetadataWSTurn(t, tc.passthrough, tc.groupID, [][]byte{
				[]byte(`{"type":"codex.response.metadata","headers":{"x-models-etag":"W/\"upstream-catalog\"","x-codex-other":"kept"}}`),
				[]byte(`{"type":"response.completed","response":{"id":"resp_metadata_etag","model":"gpt-5.1","usage":{"input_tokens":1,"output_tokens":1}}}`),
			})
			metadata := codexMetadataEvent(t, events)
			require.Equal(t, `W/"gateway-manifest"`, gjson.GetBytes(metadata, "headers.x-models-etag").String())
			require.Equal(t, "kept", gjson.GetBytes(metadata, "headers.x-codex-other").String())
		})
	}
}

func TestCodexResponseMetadataETagNotRewrittenAfterConfiguredManifestOverWebSocket(t *testing.T) {
	const groupID int64 = 96_031
	svc := &OpenAIGatewayService{}
	svc.RecordCodexModelsManifestETag(groupID, &OpenAIModelsResponse{
		ETag:         `W/"scheduled-manifest"`,
		upstreamETag: `W/"upstream-catalog"`,
	})
	// The group is now served from its configuration: no upstream ETag.
	svc.RecordCodexModelsManifestETag(groupID, &OpenAIModelsResponse{ETag: `W/"configured-manifest"`})

	events := runCodexMetadataWSTurn(t, false, groupID, [][]byte{
		[]byte(`{"type":"codex.response.metadata","headers":{"x-models-etag":"W/\"upstream-catalog\"","x-codex-other":"kept"}}`),
		[]byte(`{"type":"response.completed","response":{"id":"resp_metadata_configured","model":"gpt-5.1","usage":{"input_tokens":1,"output_tokens":1}}}`),
	})
	metadata := codexMetadataEvent(t, events)
	require.False(t, gjson.GetBytes(metadata, "headers.x-models-etag").Exists())
	require.Equal(t, "kept", gjson.GetBytes(metadata, "headers.x-codex-other").String())
}
