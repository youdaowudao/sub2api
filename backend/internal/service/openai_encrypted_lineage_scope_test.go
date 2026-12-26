//go:build !red_old

package service

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/stretchr/testify/require"
)

func TestOpenAIInvalidEncryptedLineagePerDigestExpiry(t *testing.T) {
	t.Parallel()
	raw := NewOpenAIWSStateStore(nil)
	full := make([]string, 0, openAIWSInvalidEncryptedDigestsPerSession)
	for i := range openAIWSInvalidEncryptedDigestsPerSession {
		full = append(full, openAIEncryptedContentDigest(fmt.Sprintf("fill-%d", i)))
	}
	raw.MarkSessionInvalidEncryptedContent(1, "acct:21:601", full, time.Minute)
	store, ok := raw.(*defaultOpenAIWSStateStore)
	require.True(t, ok)

	// 纯溢出不延长桶过期时间。
	store.sessionInvalidEncryptedMu.RLock()
	beforeExp := store.sessionInvalidEncrypted["1:acct:21:601"].expiresAt
	store.sessionInvalidEncryptedMu.RUnlock()

	raw.MarkSessionInvalidEncryptedContent(1, "acct:21:601", []string{"overflow-new"}, 2*time.Hour)
	store.sessionInvalidEncryptedMu.RLock()
	afterExp := store.sessionInvalidEncrypted["1:acct:21:601"].expiresAt
	store.sessionInvalidEncryptedMu.RUnlock()
	require.Equal(t, beforeExp, afterExp)
	require.NotContains(t, raw.GetSessionInvalidEncryptedContentDigests(1, "acct:21:601"), "overflow-new")

	// 过期摘要在写入批量新摘要时可回收槽位。
	store.sessionInvalidEncryptedMu.Lock()
	binding := store.sessionInvalidEncrypted["1:acct:21:601"]
	for i := range 5 {
		binding.digests[full[i]] = time.Now().Add(-time.Second)
	}
	store.sessionInvalidEncrypted["1:acct:21:601"] = binding
	store.sessionInvalidEncryptedMu.Unlock()

	batch := []string{"reclaimed-0", "reclaimed-1", "reclaimed-2"}
	raw.MarkSessionInvalidEncryptedContent(1, "acct:21:601", batch, time.Minute)
	got := raw.GetSessionInvalidEncryptedContentDigests(1, "acct:21:601")
	require.NotContains(t, got, full[0])
	for _, d := range batch {
		require.Contains(t, got, d)
	}

	// 定期清理会移除活跃桶内的已过期摘要。
	store.sessionInvalidEncryptedMu.Lock()
	binding = store.sessionInvalidEncrypted["1:acct:21:601"]
	binding.digests["reclaimed-0"] = time.Now().Add(-time.Second)
	store.sessionInvalidEncrypted["1:acct:21:601"] = binding
	cleanupExpiredInvalidEncryptedBindings(store.sessionInvalidEncrypted, time.Now(), 100)
	_, stillInMap := store.sessionInvalidEncrypted["1:acct:21:601"].digests["reclaimed-0"]
	store.sessionInvalidEncryptedMu.Unlock()
	require.False(t, stillInMap)

	raw.MarkSessionInvalidEncryptedContent(1, "acct:21:blank", []string{" ", "\t"}, time.Minute)
	require.Nil(t, raw.GetSessionInvalidEncryptedContentDigests(1, "acct:21:blank"))
}

func TestExtractOpenAIInvalidEncryptedItemIDs(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		msg  string
		want []string
	}{
		{
			name: "compaction_item_with_reason",
			msg:  "The encrypted content for item cmp_abc123 could not be verified. Reason: Encrypted content item_id did not match the target item id.",
			want: []string{"cmp_abc123"},
		},
		{
			name: "reasoning_item_with_period",
			msg:  "The encrypted content for item rs_0123-def.",
			want: []string{"rs_0123-def"},
		},
		{
			name: "quoted_item_id",
			msg:  `The encrypted content for item "rs_double" could not be verified`,
			want: []string{"rs_double"},
		},
		{
			name: "item_id_separator",
			msg:  "The encrypted content for item_id: cmp_colon could not be verified",
			want: []string{"cmp_colon"},
		},
		{
			name: "generic_without_item",
			msg:  "The encrypted content could not be verified",
			want: nil,
		},
		{
			name: "reason_only_without_for_item",
			msg:  "Reason: Encrypted content item_id did not match the target item id.",
			want: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, extractOpenAIInvalidEncryptedItemIDs(tc.msg))
		})
	}
}

func TestCollectOpenAIEncryptedContentDigestsForErrorRaw(t *testing.T) {
	t.Parallel()

	multiPayload := []byte(`{"input":[
		{"type":"compaction","id":"cmp_bad","encrypted_content":"enc-cmp-bad"},
		{"type":"compaction","id":"cmp_good","encrypted_content":"enc-cmp-good"},
		{"type":"reasoning","id":"rs_1","encrypted_content":"enc-rs-1","summary":[{"type":"summary_text","text":"s1"}]},
		{"type":"message","role":"user","content":"continue"}
	]}`)

	cases := []struct {
		name         string
		payload      []byte
		errMsg       string
		wantTargeted bool
		wantDigests  []string
	}{
		{
			name:         "named_compaction",
			payload:      multiPayload,
			errMsg:       "The encrypted content for item cmp_bad could not be verified. Reason: Encrypted content item_id did not match the target item id.",
			wantTargeted: true,
			wantDigests:  []string{openAIEncryptedContentDigest("enc-cmp-bad")},
		},
		{
			name:         "named_reasoning",
			payload:      multiPayload,
			errMsg:       "The encrypted content for item rs_1 could not be verified.",
			wantTargeted: true,
			wantDigests:  []string{openAIEncryptedContentDigest("enc-rs-1")},
		},
		{
			name:         "unmatched_item_falls_back_untargeted",
			payload:      multiPayload,
			errMsg:       "The encrypted content for item cmp_other could not be verified.",
			wantTargeted: false,
			wantDigests: []string{
				openAIEncryptedContentDigest("enc-cmp-bad"),
				openAIEncryptedContentDigest("enc-cmp-good"),
				openAIEncryptedContentDigest("enc-rs-1"),
			},
		},
		{
			name:         "generic_single_unique_item",
			payload:      []byte(`{"input":[{"type":"compaction","id":"cmp_only","encrypted_content":"enc-only"},{"type":"message","role":"user","content":"continue"}]}`),
			errMsg:       "The encrypted content could not be verified",
			wantTargeted: true,
			wantDigests:  []string{openAIEncryptedContentDigest("enc-only")},
		},
		{
			name:         "previous_response_id_disables_single_item_targeting",
			payload:      []byte(`{"previous_response_id":"resp_prev","input":[{"type":"reasoning","id":"rs_delta","encrypted_content":"enc-delta"}]}`),
			errMsg:       "The encrypted content could not be verified",
			wantTargeted: false,
			wantDigests:  []string{openAIEncryptedContentDigest("enc-delta")},
		},
		{
			name:         "unmatched_id_on_single_item_is_untargeted",
			payload:      []byte(`{"input":[{"type":"reasoning","id":"rs_local","encrypted_content":"enc-local"}]}`),
			errMsg:       "The encrypted content for item cmp_other could not be verified.",
			wantTargeted: false,
			wantDigests:  []string{openAIEncryptedContentDigest("enc-local")},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			digests, targeted := collectOpenAIEncryptedContentDigestsForErrorRaw(tc.payload, tc.errMsg)
			require.Equal(t, tc.wantTargeted, targeted)
			require.Equal(t, tc.wantDigests, digests)
		})
	}
}

func TestOpenAIInvalidEncryptedContentAccountLineageIsolation(t *testing.T) {
	t.Parallel()

	svc := &OpenAIGatewayService{
		openaiWSStateStore: NewOpenAIWSStateStore(nil),
	}
	badDigest := openAIEncryptedContentDigest("enc-bad")
	ambiguousDigest := openAIEncryptedContentDigest("enc-ambiguous")

	svc.markOpenAIWSInvalidEncryptedContentLineageForAccount(9, "scope-a", 21, 501, []string{badDigest}, true)
	svc.markOpenAIWSInvalidEncryptedContentLineageForAccount(9, "scope-a", 21, 501, []string{ambiguousDigest}, false)

	// 同分组、同 API Key、同账号的其他线程仅能看到精准记录。
	otherThread := svc.invalidEncryptedContentDigestsForAccount(9, "scope-b", 21, 501)
	require.Contains(t, otherThread, badDigest)
	require.NotContains(t, otherThread, ambiguousDigest)

	// 同线程在同账号下可同时看到精准和会话级记录。
	sameThread := svc.invalidEncryptedContentDigestsForAccount(9, "scope-a", 21, 501)
	require.Contains(t, sameThread, badDigest)
	require.Contains(t, sameThread, ambiguousDigest)

	// 不同账号、不同 API Key、不同分组以及 apiKeyID=0 均隔离。
	require.Empty(t, svc.invalidEncryptedContentDigestsForAccount(9, "scope-a", 21, 502))
	require.Empty(t, svc.invalidEncryptedContentDigestsForAccount(9, "scope-b", 21, 502))
	require.Empty(t, svc.invalidEncryptedContentDigestsForAccount(9, "scope-b", 22, 501))
	require.Empty(t, svc.invalidEncryptedContentDigestsForAccount(10, "scope-b", 21, 501))
	require.Empty(t, svc.invalidEncryptedContentDigestsForAccount(9, "scope-b", 0, 501))
}

func TestInvalidEncryptedTurnUsesWSBudgetAndKeepsOnlyNamedDigest(t *testing.T) {
	budget := httputil.NewBodyMemoryBudget(64 << 20)
	ctx, release := httputil.WithRequestBodyMemoryBudget(context.Background(), budget)
	defer release()
	ctx, closeWS, err := httputil.BeginWSRequestBodyMemory(ctx, 2<<20)
	require.NoError(t, err)
	defer closeWS()

	svc := &OpenAIGatewayService{openaiWSStateStore: NewOpenAIWSStateStore(nil)}
	payload := []byte(`{"input":[{"type":"reasoning","id":"rs_keep","encrypted_content":"keep"},{"type":"compaction","id":"cmp_bad","encrypted_content":"` + strings.Repeat(`\u0061`, 8192) + `"}]}`)
	tracker := openAIWSInvalidEncryptedTurnTracker{svc: svc, groupID: 9, sessionHash: "review", apiKeyID: 21, accountID: 501, payload: payload}
	before := budget.Snapshot().WSUsed
	require.NoError(t, tracker.record(ctx, "The encrypted content could not be verified."))
	require.Equal(t, before, budget.Snapshot().WSUsed)
	require.NoError(t, tracker.recordFailed(ctx, []byte(`{"response":{"error":{"code":"invalid_encrypted_content","message":"The encrypted content for item cmp_bad could not be verified."}}}`)))
	tracker.flush()
	require.Equal(t, before, budget.Snapshot().WSUsed)
	require.Equal(t, map[string]struct{}{openAIEncryptedContentDigest(strings.Repeat("a", 8192)): {}}, svc.invalidEncryptedContentDigestsForAccount(9, "review", 21, 501))
	require.Empty(t, svc.invalidEncryptedContentDigestsForAccount(9, "review", 21, 502))

	// A failed terminal inspection must discard this turn's generic guess
	// without affecting the precise digest from the previous turn.
	failed := openAIWSInvalidEncryptedTurnTracker{svc: svc, groupID: 9, sessionHash: "review", apiKeyID: 21, accountID: 503, payload: payload}
	require.NoError(t, failed.record(ctx, "invalid_encrypted_content"))
	require.NotEmpty(t, failed.pendingUntargeted)
	// Pin the handler fixture's rejection to decoding response.error.message.
	// The initial read credit remains live here, so give the turn 24 KiB free.
	snapshot := budget.Snapshot()
	require.True(t, budget.SetLimits(snapshot.Limit, snapshot.WSLimit, before+(24<<10), snapshot.UserWSLimit))
	message := strings.Repeat(`\u0061`, 1024)
	err = failed.recordFailed(ctx, []byte(`{"response":{"error":{"code":"rate_limit_exceeded","message":"`+message+`"}}}`))
	require.ErrorIs(t, err, httputil.ErrRequestBodyMemoryBudget)
	var rejection *httputil.BodyMemoryBudgetRejection
	require.ErrorAs(t, err, &rejection)
	require.True(t, rejection.ConnectionExceeded)
	require.Equal(t, int64(24<<10), rejection.ConnectionLimit-rejection.ConnectionUsed)
	require.Equal(t, int64(4*(len(message)+2)+8192), rejection.Requested)
	require.Equal(t, snapshot.WSDenied+1, budget.Snapshot().WSDenied)
	failed.flush()
	require.Empty(t, svc.invalidEncryptedContentDigestsForAccount(9, "review", 21, 503))
	require.Contains(t, svc.invalidEncryptedContentDigestsForAccount(9, "other", 21, 501), openAIEncryptedContentDigest(strings.Repeat("a", 8192)))
	require.Equal(t, before, budget.Snapshot().WSUsed)
	require.True(t, budget.SetLimit(64<<20))

	// The next turn fails while decoding an escaped field. It must not
	// publish partial digests or fall back to a stale generic observation.
	next := openAIWSInvalidEncryptedTurnTracker{svc: svc, groupID: 9, sessionHash: "review", apiKeyID: 21, accountID: 502, payload: payload}
	require.NoError(t, next.record(ctx, "invalid_encrypted_content"))
	require.NotEmpty(t, next.pendingUntargeted)
	require.True(t, budget.SetLimit(2*(before+1024)))
	require.ErrorIs(t, next.record(ctx, "for item cmp_bad"), httputil.ErrRequestBodyMemoryBudget)
	next.flush()
	require.Empty(t, svc.invalidEncryptedContentDigestsForAccount(9, "review", 21, 502))
	require.Equal(t, before, budget.Snapshot().WSUsed)
}
