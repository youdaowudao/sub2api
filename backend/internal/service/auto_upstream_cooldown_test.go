//go:build !red_old

package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAutoCooldownScopeKeepsOtherEntrypointsAndBindingsAvailable(t *testing.T) {
	const model = "gemini-test"
	groupID, secondGroup := int64(11), int64(12)
	limiter := &RateLimitService{}
	ctx := beginAutoCooldown(context.Background(), limiter, &groupID, "gemini:generateContent", model, model)
	account := &Account{
		ID: 17, Platform: PlatformGemini, Type: AccountTypeAPIKey, GroupIDs: []int64{groupID, secondGroup},
		Status: StatusActive, Schedulable: true,
		Extra: map[string]any{
			AutoHTTPCooldownsExtraKey: map[string]any{
				autoCooldownScope(groupID, "gemini:generateContent", model, model): map[string]any{
					"until": time.Now().Add(time.Minute).Format(time.RFC3339),
				},
			},
		},
	}
	require.False(t, account.IsSchedulableForModelWithContext(ctx, model))
	require.True(t, account.IsSchedulableForModelWithContext(withoutAutoCooldown(ctx), model))
	require.True(t, account.IsSchedulableForModelWithContext(context.Background(), model))
	require.True(t, account.IsSchedulableForModelWithContext(beginAutoCooldown(ctx, limiter, &secondGroup, "gemini:generateContent", model, model), model))
	require.True(t, account.IsSchedulableForModelWithContext(beginAutoCooldown(ctx, limiter, &groupID, "gemini:streamGenerateContent", model, model), model))
	require.True(t, account.IsSchedulableForModelWithContext(beginAutoCooldown(ctx, limiter, &groupID, "gemini:generateContent", "other-channel-alias", model), model))
	require.Zero(t, account.GetModelRateLimitRemainingTimeWithContext(ctx, model))
}

func TestAutoCooldownObservesOnlyProvenHTTPFailureAtAbandonment(t *testing.T) {
	const model = "gemini-test"
	groupID := int64(11)
	limiter := &RateLimitService{}
	at := time.Now()
	limiter.publishAutoCooldownPolicy(AutoCooldownPolicy{
		AutoCooldownParams: AutoCooldownParams{Enabled: true, FailureThreshold: 5, WindowSeconds: 120, CooldownSeconds: 60},
		Revision:           1, EffectiveAt: at.Add(-time.Minute),
	})
	ctx := beginAutoCooldown(context.Background(), limiter, &groupID, "gemini:generateContent", model, model)
	account := &Account{ID: 17, Platform: PlatformGemini, Type: AccountTypeAPIKey, GroupIDs: []int64{groupID}}
	unproven := &UpstreamFailoverError{StatusCode: 502}
	RecordAutoCooldownAbandoned(ctx, unproven)
	require.Empty(t, autoCooldownFrom(ctx).failed)
	real := tagAutoCooldownHTTPFailure(ctx, account, model, "gemini:generateContent", autoCooldownHTTPProof{policy: limiter.autoCooldown.policy.Load(), at: at}, &UpstreamFailoverError{StatusCode: 502})
	RecordAutoCooldownAbandoned(ctx, real)
	RecordAutoCooldownAbandoned(ctx, real)
	require.Len(t, autoCooldownFrom(ctx).failed, 1)
	require.Equal(t, at, autoCooldownFrom(ctx).failed[0].At)
	require.EqualValues(t, 1, autoCooldownFrom(ctx).failed[0].Policy.Revision)
	backup := &Account{ID: 18, Platform: PlatformGemini, Type: AccountTypeAPIKey, GroupIDs: []int64{groupID}, Status: StatusActive, Schedulable: true}
	RecordAutoCooldownBackup(ctx, backup, model, "gemini:generateContent", 42, false)
	require.Nil(t, autoCooldownFrom(ctx).backup)
	RecordAutoCooldownBackup(ctx, backup, model, "gemini:generateContent", 42, true)
	require.NotNil(t, autoCooldownFrom(ctx).backup)
}

func TestAutoCooldownIgnoresPreexistingBindingButKeepsAnUnboundRequestsObservation(t *testing.T) {
	groupID := int64(11)
	limiter := &RateLimitService{}
	bound := beginAutoCooldown(context.Background(), limiter, &groupID, "responses", "model", "model")
	require.Nil(t, autoCooldownFrom(autoCooldownSelectionContext(bound, true)))
	require.True(t, autoCooldownFrom(bound).skipObservations)
	resetAutoCooldownSelection(bound)
	require.True(t, autoCooldownFrom(bound).selectionBound)

	unbound := beginAutoCooldown(context.Background(), limiter, &groupID, "responses", "model", "model")
	require.NotNil(t, autoCooldownFrom(autoCooldownSelectionContext(unbound, false)))
	MarkAutoCooldownForwardStarted(unbound)
	require.NotNil(t, autoCooldownFrom(autoCooldownStickyContext(unbound, 23, nil, map[int64]struct{}{23: {}})))
	require.False(t, autoCooldownFrom(unbound).selectionBound, "the request should keep checking automatic cooldown after abandoning its own binding")
	require.Nil(t, autoCooldownFrom(autoCooldownSelectionContext(unbound, true)))
	require.False(t, autoCooldownFrom(unbound).skipObservations)
	resetAutoCooldownSelection(unbound)
	require.NotNil(t, autoCooldownFrom(autoCooldownStickyContext(unbound, 23, nil, map[int64]struct{}{23: {}})))
	require.False(t, autoCooldownFrom(unbound).selectionBound, "a same-account retry must not carry its selection exemption into the next account")
}

func TestAutoCooldownRequiresSuccessfulTerminalResponse(t *testing.T) {
	require.True(t, autoCooldownCompletedResponsesJSON([]byte(`{"status":"completed","error":null}`)))
	require.False(t, autoCooldownCompletedResponsesJSON([]byte(`{"status":"cancelled","usage":{"output_tokens":10}}`)))
	require.False(t, autoCooldownCompletedResponsesJSON([]byte(`{"status":"incomplete","usage":{"output_tokens":10}}`)))
	require.False(t, autoCooldownCompletedResponsesJSON([]byte(`{"status":"completed","error":{"code":"failure"}}`)))
	require.True(t, autoCooldownCompletedChatJSON([]byte(`{"choices":[{"index":0,"finish_reason":"stop"}]}`)))
	require.False(t, autoCooldownCompletedChatJSON([]byte(`{"choices":[{"index":0,"finish_reason":"length"}],"usage":{"completion_tokens":12}}`)))
	require.False(t, autoCooldownCompletedChatJSON([]byte(`{"choices":[{"index":0,"finish_reason":"content_filter"}]}`)))
	require.False(t, autoCooldownCompletedChatJSON([]byte(`{"choices":[{"index":0,"finish_reason":"stop"},{"index":1,"finish_reason":"length"}],"usage":{"completion_tokens":12}}`)))
	require.False(t, autoCooldownCompletedChatJSON([]byte(`{"choices":{"finish_reason":"stop"},"usage":{"completion_tokens":12}}`)))
	require.False(t, autoCooldownCompletedChatJSON([]byte(`{"choices":[{"index":0,"finish_reason":"stop"},{"index":0,"finish_reason":"stop"}],"usage":{"completion_tokens":12}}`)))
	duplicateIndex := `{"choices":[{"index":0,"index":-1,"finish_reason":"stop"}],"usage":{"completion_tokens":12}}`
	foldedDuplicateIndex := `{"choices":[{"index":0,"Index":-1,"finish_reason":"stop"}],"usage":{"completion_tokens":12}}`
	require.False(t, autoCooldownCompletedChatJSON([]byte(duplicateIndex)))
	require.False(t, autoCooldownCompletedChatJSON([]byte(foldedDuplicateIndex)))
	require.False(t, autoCooldownCompletedResponsesJSON([]byte(`{"status":"completed","status":"incomplete"}`)))
	require.False(t, autoCooldownCompletedResponsesJSON([]byte(`{"status":"completed","ſtatus":"incomplete"}`)))
	require.False(t, autoCooldownCompletedChatJSON([]byte(`{"choices":[{"finish_reason":"stop"}`)))
	var limited autoCooldownChatTermination
	limited.observe(`{"choices":[{"index":0,"finish_reason":"length"}],"usage":{"completion_tokens":12}}`)
	require.False(t, limited.completed())
	var filtered autoCooldownChatTermination
	filtered.observe(`{"choices":[{"finish_reason":"content_filter"}],"usage":{"completion_tokens":12}}`)
	require.False(t, filtered.completed())
	var wrong autoCooldownChatTermination
	wrong.observe(`{"choices":[{"index":0,"finish_reason":"stop"}]}`)
	wrong.observe(`{"error":{"code":"overloaded"}}`)
	require.False(t, wrong.completed())
	var sseError autoCooldownChatTermination
	sseError.observe(`{"choices":[{"index":0,"finish_reason":"stop"}]}`)
	sseError.observeEvent("event: error")
	sseError.observe(`{"message":"upstream reset"}`)
	require.False(t, sseError.completed())
	var multiple autoCooldownChatTermination
	multiple.observe(`{"choices":[{"index":0,"finish_reason":"stop"},{"index":1,"delta":{"content":"hello"}}]}`)
	require.False(t, multiple.completed())
	multiple.observe(" ")
	multiple.observe(`{"choices":[{"index":1,"finish_reason":"stop"}]}`)
	require.True(t, multiple.completed())
	var wrongShape autoCooldownChatTermination
	wrongShape.observe(`{"choices":{"finish_reason":"stop"}}`)
	require.False(t, wrongShape.completed())
	var wrongIndex autoCooldownChatTermination
	wrongIndex.observe(`{"choices":[{"index":0,"finish_reason":"stop"},{"index":"bad","delta":{"content":"unconfirmed"}}],"usage":{"completion_tokens":12}}`)
	require.False(t, wrongIndex.completed())
	var duplicateFields autoCooldownChatTermination
	duplicateFields.observe(duplicateIndex)
	require.False(t, duplicateFields.completed())
	var foldedDuplicateFields autoCooldownChatTermination
	foldedDuplicateFields.observe(foldedDuplicateIndex)
	require.False(t, foldedDuplicateFields.completed())
}

func TestAutoCooldownPolicyComesFromResponseHeaderTime(t *testing.T) {
	groupID := int64(11)
	limiter := &RateLimitService{}
	params := AutoCooldownParams{Enabled: true, FailureThreshold: 5, WindowSeconds: 120, CooldownSeconds: 60}
	limiter.publishAutoCooldownPolicy(AutoCooldownPolicy{AutoCooldownParams: params, Revision: 1, EffectiveAt: time.Now().Add(-time.Minute)})
	ctx := beginAutoCooldown(context.Background(), limiter, &groupID, "gemini:generateContent", "model", "model")
	proof := captureAutoCooldownHTTPProof(ctx)
	limiter.publishAutoCooldownPolicy(AutoCooldownPolicy{AutoCooldownParams: params, Revision: 2, EffectiveAt: time.Now()})
	account := &Account{ID: 17, Platform: PlatformGemini, Type: AccountTypeAPIKey, GroupIDs: []int64{groupID}}
	tagged := tagAutoCooldownHTTPFailure(ctx, account, "model", "gemini:generateContent", proof, &UpstreamFailoverError{StatusCode: 503})
	require.NotNil(t, tagged.autoCooldown)
	require.EqualValues(t, 1, tagged.autoCooldown.Policy.Revision)
}
