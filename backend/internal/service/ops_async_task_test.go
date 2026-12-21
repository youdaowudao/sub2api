//go:build !red_old

package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAsyncTaskEvidenceIdentityAndSafeMetadata(t *testing.T) {
	a := NewOpsAsyncTask("grok_video", "fixture-id", "generation", 1, 2, 3, 4)
	b := NewOpsAsyncTask("grok_video", "fixture-id", "generation", 1, 2, 3, 5)
	require.NotEqual(t, a.DedupeKey, b.DedupeKey)
	require.Equal(t, a.DedupeKey, NewOpsAsyncTask("grok_video", "fixture-id", "generation", 1, 2, 3, 4).DedupeKey)
	entry := OpsAsyncFailure(a, 502, "upstream", `{"prompt":"synthetic-private-prompt","error":"failure"}`)
	entry.Model = strings.Repeat("合法", 100)
	entry.APIKeyPrefix = "fixture-private"
	entry.UpstreamErrors = []*OpsUpstreamErrorEvent{{Message: "failed Authorization: Bearer synthetic-private-value", UpstreamResponseBody: "synthetic-image-payload", ReportedHeaders: map[string]string{"x-fixture": "private"}}}
	NormalizeAsyncTaskLog(entry)
	require.NotContains(t, entry.ErrorMessage, "synthetic-private-prompt")
	require.NotContains(t, SafeAsyncTaskReason("bad prompt: private fixture words"), "private fixture words")
	require.NotContains(t, SafeAsyncTaskReason(`{"text":"private fixture words"}`), "private fixture words")
	require.NotContains(t, SafeAsyncTaskReason(`Your prompt "private fixture words" was rejected`), "private fixture words")
	require.NotContains(t, SafeAsyncTaskReason("Prompt rejected by policy: private fixture words"), "private fixture words")
	require.NotContains(t, SafeAsyncTaskReason("Input was rejected: private fixture words"), "private fixture words")
	require.NotContains(t, SafeAsyncTaskReason("provider\x00failed"), "\x00")
	require.LessOrEqual(t, len(entry.Model), 100)
	require.Empty(t, entry.APIKeyPrefix)
	require.Empty(t, entry.UpstreamErrors[0].UpstreamResponseBody)
	require.Empty(t, entry.UpstreamErrors[0].ReportedHeaders)
	require.NotContains(t, entry.UpstreamErrors[0].Message, "synthetic-private-value")
	require.NotNil(t, DecodeOpsAsyncTask(EncodeOpsAsyncTask(a)))
}
