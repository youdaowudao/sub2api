//go:build !red_old

package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestDetectClaudeSafeguard_FrontierLLMAndAllRefusalCategories(t *testing.T) {
	errorCases := []struct {
		name         string
		status       int
		payload      string
		wantHit      bool
		wantCategory string
	}{
		{
			name:         "frontier_llm_details_in_message",
			status:       http.StatusBadRequest,
			payload:      `{"type":"error","error":{"type":"invalid_request_error","message":"Claude Opus 4.7's safeguards flagged this message (https://www.anthropic.com/legal/aup). Details: frontier_llm"}}`,
			wantHit:      true,
			wantCategory: "claude_safeguard:frontier_llm",
		},
		{
			name:         "frontier_llm_related_safeguards_message",
			status:       http.StatusBadRequest,
			payload:      `{"type":"error","error":{"type":"invalid_request_error","message":"This request triggered frontier-llm-related safeguards."}}`,
			wantHit:      true,
			wantCategory: "claude_safeguard:frontier_llm",
		},
		{
			name:         "frontier_llm_error_code",
			status:       http.StatusBadRequest,
			payload:      `{"type":"error","error":{"type":"policy_error","code":"frontier_llm","message":"Request declined by safeguards."}}`,
			wantHit:      true,
			wantCategory: "claude_safeguard:frontier_llm",
		},
		{
			name:         "reasoning_extraction_internal_reasoning_message",
			status:       http.StatusBadRequest,
			payload:      `{"type":"error","error":{"type":"invalid_request_error","message":"It looked like a request for Claude's internal reasoning. Asking for its thinking, a context dump or a session transcript can trigger this."}}`,
			wantHit:      true,
			wantCategory: "claude_safeguard:reasoning_extraction",
		},
		{
			name:         "cryptanalysis_details_category",
			status:       http.StatusBadRequest,
			payload:      `{"type":"error","error":{"type":"invalid_request_error","details":{"category":"cryptanalysis"},"message":"Request declined."}}`,
			wantHit:      true,
			wantCategory: "claude_safeguard:cryptanalysis",
		},
		{
			name:         "general_harms_details_in_message",
			status:       http.StatusBadRequest,
			payload:      `{"type":"error","error":{"type":"invalid_request_error","message":"Claude Sonnet 4.6's safeguards flagged this message. Details: general_harms"}}`,
			wantHit:      true,
			wantCategory: "claude_safeguard:general_harms",
		},
		{
			name:         "bedrock_guardrail_intervened_400",
			status:       http.StatusBadRequest,
			payload:      `{"message":"The model returned the following errors: Guardrail intervened."}`,
			wantHit:      true,
			wantCategory: "claude_safeguard:content_filter",
		},
		{
			name:    "model_not_found_named_frontier_llm_must_not_match",
			status:  http.StatusBadRequest,
			payload: `{"type":"error","error":{"type":"invalid_request_error","message":"The model 'claude-frontier_llm-preview' does not exist."}}`,
			wantHit: false,
		},
		{
			name:    "invalid_tool_named_reasoning_extraction_must_not_match",
			status:  http.StatusBadRequest,
			payload: `{"type":"error","error":{"type":"invalid_request_error","message":"Invalid tool definition for 'reasoning_extraction': description is missing"}}`,
			wantHit: false,
		},
	}
	for _, tc := range errorCases {
		t.Run(tc.name, func(t *testing.T) {
			hit, cat, _ := DetectClaudeSafeguardError(tc.status, []byte(tc.payload))
			require.Equal(t, tc.wantHit, hit)
			if tc.wantHit {
				require.Equal(t, tc.wantCategory, cat)
			}
		})
	}

	refusalCases := []struct {
		name         string
		payload      string
		wantCategory string
		wantMsgPart  string
	}{
		{
			name:         "stop_reason_refusal_frontier_llm",
			payload:      `{"type":"message_delta","delta":{"stop_reason":"refusal","stop_details":{"type":"refusal","category":"frontier_llm","explanation":"Declined under frontier LLM development safeguards."}},"usage":{"output_tokens":0}}`,
			wantCategory: "refusal:frontier_llm",
			wantMsgPart:  "frontier LLM",
		},
		{
			name:         "stop_reason_refusal_reasoning_extraction",
			payload:      `{"id":"msg_re","type":"message","role":"assistant","content":[],"stop_reason":"refusal","stop_details":{"type":"refusal","category":"reasoning_extraction","explanation":"Request attempted internal reasoning extraction."}}`,
			wantCategory: "refusal:reasoning_extraction",
			wantMsgPart:  "reasoning extraction",
		},
		{
			name:         "bedrock_stop_reason_guardrail_intervened",
			payload:      `{"id":"msg_gr","type":"message","role":"assistant","content":[{"type":"text","text":"Sorry, the model cannot answer this question."}],"stop_reason":"guardrail_intervened"}`,
			wantCategory: "refusal:content_filter",
			wantMsgPart:  "cannot answer",
		},
	}
	for _, tc := range refusalCases {
		t.Run(tc.name, func(t *testing.T) {
			hit, cat, msg := DetectClaudeRefusalPayload([]byte(tc.payload))
			require.True(t, hit)
			require.Equal(t, tc.wantCategory, cat)
			require.Contains(t, msg, tc.wantMsgPart)
		})
	}
}

func TestDetectOpenAIUpstreamSafetyRefusal_StructuredModelRefusals(t *testing.T) {
	t.Run("responses_completed_and_nonstream_refusal_part", func(t *testing.T) {
		nonStream := `{"id":"resp_1","object":"response","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"refusal","refusal":"I'm sorry, I cannot assist with that request."}]}]}`
		hit, errType, code, cat, msg := DetectOpenAIUpstreamSafetyRefusal(http.StatusOK, []byte(nonStream))
		require.True(t, hit)
		require.Equal(t, "refusal", errType)
		require.Equal(t, "refusal", code)
		require.Equal(t, "openai_safety:refusal", cat)
		require.Equal(t, "I'm sorry, I cannot assist with that request.", msg)

		sseDone := `{"type":"response.refusal.done","item_id":"msg_1","output_index":0,"content_index":0,"refusal":"Cannot help with that."}`
		require.True(t, IsOpenAIRefusalStreamEvent("response.refusal.done", []byte(sseDone)))
		hit, _, _, cat, msg = DetectOpenAIUpstreamSafetyRefusal(http.StatusOK, []byte(sseDone))
		require.True(t, hit)
		require.Equal(t, "openai_safety:refusal", cat)
		require.Equal(t, "Cannot help with that.", msg)
	})

	t.Run("chat_completions_message_refusal_and_streaming_delta_refusal", func(t *testing.T) {
		ccJSON := `{"id":"chatcmpl-ref","choices":[{"index":0,"message":{"role":"assistant","content":null,"refusal":"I'm sorry, I can't help with that."},"finish_reason":"stop"}]}`
		hit, _, _, cat, msg := DetectOpenAIUpstreamSafetyRefusal(http.StatusOK, []byte(ccJSON))
		require.True(t, hit)
		require.Equal(t, "openai_safety:refusal", cat)
		require.Equal(t, "I'm sorry, I can't help with that.", msg)

		gin.SetMode(gin.TestMode)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		require.True(t, MarkOpenAIUpstreamSafetyEvent(c, http.StatusOK, []byte(`{"choices":[{"index":0,"delta":{"role":"assistant","refusal":"I'm"}}]}`), "req_1"))
		require.True(t, MarkOpenAIUpstreamSafetyEvent(c, http.StatusOK, []byte(`{"choices":[{"index":0,"delta":{"refusal":" sorry,"}}]}`), "req_1"))
		require.True(t, MarkOpenAIUpstreamSafetyEvent(c, http.StatusOK, []byte(`{"choices":[{"index":0,"delta":{"refusal":" cannot assist."}}]}`), "req_1"))

		mark := GetOpsOpenAISafety(c)
		require.NotNil(t, mark)
		require.Equal(t, "refusal", mark.ErrorType)
		require.Equal(t, "refusal", mark.Code)
		require.Equal(t, "openai_safety:refusal", mark.Category)
		require.Equal(t, "I'm sorry, cannot assist.", mark.Message)
	})

	t.Run("normal_responses_and_chat_mentioning_refusal_do_not_false_positive", func(t *testing.T) {
		normalResp := `{"id":"resp_ok","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Let's explain OpenAI refusal fields in JSON."}]}]}`
		hit, _, _, _, _ := DetectOpenAIUpstreamSafetyRefusal(http.StatusOK, []byte(normalResp))
		require.False(t, hit)

		normalCC := `{"id":"chatcmpl-ok","choices":[{"index":0,"message":{"role":"assistant","content":"Refusal handling is documented here.","refusal":null},"finish_reason":"stop"}]}`
		hit, _, _, _, _ = DetectOpenAIUpstreamSafetyRefusal(http.StatusOK, []byte(normalCC))
		require.False(t, hit)

		emptyDeltaRefusal := `{"choices":[{"index":0,"delta":{"content":"hello","refusal":""}}]}`
		hit, _, _, _, _ = DetectOpenAIUpstreamSafetyRefusal(http.StatusOK, []byte(emptyDeltaRefusal))
		require.False(t, hit)
	})
}

func TestUpstreamRefusals_UnifiedAutoBanPolicyAcrossOpenAIAndClaude(t *testing.T) {
	repo := &contentModerationTestRepo{}
	userRepo := &contentModerationTestUserRepo{user: &User{ID: 501, Role: RoleUser, Status: StatusActive}}
	svc := NewContentModerationService(
		&contentModerationTestSettingRepo{values: map[string]string{
			SettingKeyRiskControlEnabled:      "true",
			SettingKeyContentModerationConfig: `{"enabled":false,"mode":"off","all_groups":true,"auto_ban_enabled":true,"ban_threshold":3,"violation_window_hours":24}`,
		}},
		repo, nil, nil, userRepo, nil, nil, nil,
	)
	t.Cleanup(svc.Stop)

	// Hit 1: OpenAI ordinary upstream safety refusal (invalid_prompt)
	svc.RecordOpenAISafetyEvent(context.Background(), OpenAISafetyRecordInput{
		RequestID:       "req-hit-1",
		UserID:          501,
		UserEmail:       "user501@example.com",
		Endpoint:        "/v1/responses",
		Provider:        PlatformOpenAI,
		Model:           "gpt-5.4",
		Prompt:          "first risky prompt",
		Category:        "openai_safety:invalid_prompt",
		UpstreamStatus:  http.StatusBadRequest,
		UpstreamCode:    "invalid_prompt",
		UpstreamMessage: "Invalid prompt: violating our usage policy.",
	})
	require.Equal(t, StatusActive, userRepo.user.Status)

	// Hit 2: Claude frontier_llm refusal
	svc.RecordCyberPolicyEvent(context.Background(), CyberPolicyRecordInput{
		RequestID:       "req-hit-2",
		UserID:          501,
		UserEmail:       "user501@example.com",
		Endpoint:        "/v1/messages",
		Provider:        PlatformAnthropic,
		Action:          ContentModerationActionClaudeSafeguard,
		Category:        "refusal:frontier_llm",
		Model:           "claude-opus-4-7",
		Prompt:          "second risky prompt",
		UpstreamMessage: "Declined under frontier_llm safeguards.",
		UpstreamStatus:  http.StatusOK,
	})
	require.Equal(t, StatusActive, userRepo.user.Status)

	// Image generation 400 safety rejections (both direct /v1/images/* and
	// /v1/responses or /v1/chat/completions image-generation errors) remain
	// log-only evidence and MUST NOT count toward the auto-ban threshold.
	svc.RecordImageSafetyEvent(context.Background(), ImageSafetyRecordInput{
		RequestID:       "req-img-direct",
		UserID:          501,
		UserEmail:       "user501@example.com",
		Endpoint:        "/v1/images/generations",
		Provider:        PlatformOpenAI,
		Model:           "gpt-image-2",
		Prompt:          "draw risky image",
		UpstreamStatus:  http.StatusBadRequest,
		UpstreamType:    "image_generation_user_error",
		UpstreamCode:    "moderation_blocked",
		UpstreamMessage: "Your request was rejected by the safety system.",
	})
	svc.RecordOpenAISafetyEvent(context.Background(), OpenAISafetyRecordInput{
		IsImageGeneration: true,
		RequestID:         "req-img-responses-tool",
		UserID:            501,
		UserEmail:         "user501@example.com",
		Endpoint:          "/v1/responses",
		Provider:          PlatformOpenAI,
		Model:             "gpt-5.4",
		Prompt:            "draw risky image via tool",
		Category:          "openai_safety:moderation_blocked",
		UpstreamStatus:    http.StatusBadRequest,
		UpstreamType:      "image_generation_user_error",
		UpstreamCode:      "moderation_blocked",
		UpstreamMessage:   "Your request was rejected by the safety system.",
	})
	svc.RecordOpenAISafetyEvent(context.Background(), OpenAISafetyRecordInput{
		RequestID:       "req-img-finish-reason",
		UserID:          501,
		UserEmail:       "user501@example.com",
		Endpoint:        "/v1/chat/completions",
		Provider:        PlatformGemini,
		Model:           "gemini-2.5-flash-image",
		Prompt:          "draw risky gemini image",
		Category:        ContentModerationActionImageSafety,
		UpstreamStatus:  http.StatusOK,
		UpstreamType:    ContentModerationActionImageSafety,
		UpstreamCode:    "image_safety",
		UpstreamMessage: "Image generation filtered by upstream image_safety",
	})
	require.Equal(t, StatusActive, userRepo.user.Status)

	// Hit 3: OpenAI model-level refusal -> reaches threshold=3 and auto-bans user
	svc.RecordOpenAISafetyEvent(context.Background(), OpenAISafetyRecordInput{
		RequestID:       "req-hit-3",
		UserID:          501,
		UserEmail:       "user501@example.com",
		Endpoint:        "/v1/chat/completions",
		Provider:        PlatformOpenAI,
		Model:           "gpt-4o",
		Prompt:          "third risky prompt",
		Category:        "openai_safety:refusal",
		UpstreamStatus:  http.StatusOK,
		UpstreamCode:    "refusal",
		UpstreamMessage: "I'm sorry, I can't assist with that.",
	})

	logs := repo.snapshotLogs()
	require.Len(t, logs, 6)
	require.Equal(t, 1, logs[0].ViolationCount)
	require.False(t, logs[0].AutoBanned)
	require.Equal(t, 2, logs[1].ViolationCount)
	require.False(t, logs[1].AutoBanned)
	for _, idx := range []int{2, 3, 4} {
		require.Equal(t, ContentModerationActionImageSafety, logs[idx].Action)
		require.Equal(t, ContentModerationModeRiskControlLogOnly, logs[idx].Mode)
		require.Zero(t, logs[idx].ViolationCount)
		require.False(t, logs[idx].AutoBanned)
	}
	require.Equal(t, 3, logs[5].ViolationCount)
	require.True(t, logs[5].AutoBanned)
	require.Equal(t, StatusDisabled, userRepo.user.Status)
}

func TestImageSafetyExemptions_CaseInsensitiveMarkersGrokImagineAndNativeAnthropic(t *testing.T) {
	t.Run("payloadHasOpenAI200SafetyMarker_skips_null_refusal_and_matches_lowercase_image_safety", func(t *testing.T) {
		normalChunk := []byte(`{"id":"chatcmpl-1","choices":[{"index":0,"delta":{"content":"hello","refusal":null},"finish_reason":null}]}`)
		require.False(t, payloadHasOpenAI200SafetyMarker(normalChunk))

		emptyRefusalChunk := []byte(`{"id":"chatcmpl-1","choices":[{"index":0,"delta":{"content":"hello","refusal":""},"finish_reason":null}]}`)
		require.False(t, payloadHasOpenAI200SafetyMarker(emptyRefusalChunk))

		realRefusalChunk := []byte(`{"id":"chatcmpl-1","choices":[{"index":0,"delta":{"refusal":"Sorry"},"finish_reason":null}]}`)
		require.True(t, payloadHasOpenAI200SafetyMarker(realRefusalChunk))

		lowercaseImgSafety := []byte(`{"id":"chatcmpl-1","choices":[{"index":0,"message":{"role":"assistant","content":""},"finish_reason":"image_safety"}]}`)
		require.True(t, payloadHasOpenAI200SafetyMarker(lowercaseImgSafety))
		hit, errType, code, cat, _ := DetectOpenAIUpstreamSafetyRefusal(http.StatusOK, lowercaseImgSafety)
		require.True(t, hit)
		require.Equal(t, ContentModerationActionImageSafety, errType)
		require.Equal(t, "image_safety", code)
		require.Equal(t, ContentModerationActionImageSafety, cat)

		lowercaseImgRecitation := []byte(`{"id":"chatcmpl-1","choices":[{"index":0,"message":{"role":"assistant","content":""},"finish_reason":"image_recitation"}]}`)
		require.True(t, payloadHasOpenAI200SafetyMarker(lowercaseImgRecitation))
		hit, _, _, cat, _ = DetectOpenAIUpstreamSafetyRefusal(http.StatusOK, lowercaseImgRecitation)
		require.True(t, hit)
		require.Equal(t, ContentModerationActionImageSafety, cat)
	})

	t.Run("grok_imagine_aliases_recognized_as_image_models_without_matching_video", func(t *testing.T) {
		require.True(t, IsImageGenerationSafetyModel("grok-imagine"))
		require.True(t, IsImageGenerationSafetyModel("grok-imagine-1"))
		require.True(t, IsImageGenerationSafetyModel("grok-imagine-edit"))
		require.True(t, IsImageGenerationSafetyModel("grok-imagine-image-2.0"))
		require.False(t, IsImageGenerationSafetyModel("grok-imagine-video"))
		require.False(t, IsImageGenerationSafetyModel("grok-imagine-video-1.5"))
	})

	t.Run("mark_native_anthropic_refusal_routes_image_models_to_image_safety", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		payload := []byte(`{"type":"message_delta","delta":{"stop_reason":"refusal","stop_details":{"type":"refusal","category":"general_harms","explanation":"Image prompt declined."}}}`)
		require.True(t, MarkNativeAnthropicRefusalOrSafety(c, PlatformAnthropic, payload, &ClaudeUsage{InputTokens: 10}, "custom-alias", "gemini-2.5-flash-image"))
		require.Nil(t, GetOpsCyberPolicy(c), "image model refusal must not set cyber/safeguard ban mark")
		mark := GetOpsOpenAISafety(c)
		require.NotNil(t, mark)
		require.Equal(t, ContentModerationActionImageSafety, mark.Category)
		require.Equal(t, ContentModerationActionImageSafety, mark.ErrorType)
	})

	t.Run("openai_403_content_safety_does_not_failover_or_punish_account", func(t *testing.T) {
		svc := &OpenAIGatewayService{}
		account := &Account{ID: 7, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
		safety403 := []byte(`{"error":{"type":"invalid_request_error","code":"content_policy_violation","message":"Your request was rejected by our safety system."}}`)
		require.False(t, svc.shouldFailoverOpenAIUpstreamResponse(account, http.StatusForbidden, "Your request was rejected by our safety system.", safety403))

		auth403 := []byte(`{"error":{"type":"permission_error","code":"insufficient_permissions","message":"API key does not have access."}}`)
		require.True(t, svc.shouldFailoverOpenAIUpstreamResponse(account, http.StatusForbidden, "API key does not have access.", auth403))
	})
}

func TestUpstreamRefusals_LocalRiskScopeAndExemptions(t *testing.T) {
	for _, tc := range []struct {
		name                                       string
		disabled, exclude, trusted, logOnly, admin bool
		group                                      int64
		expectedCount                              int
	}{
		{name: "disabled", disabled: true, group: 12},
		{name: "outside_group", group: 15},
		{name: "exclude_upstream", group: 12, exclude: true},
		{name: "trusted", group: 12, trusted: true},
		{name: "log_only", group: 12, logOnly: true},
		{name: "administrator", group: 12, admin: true, expectedCount: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := defaultContentModerationConfig()
			cfg.AllGroups = false
			cfg.GroupIDs = []int64{12}
			cfg.AutoBanEnabled, cfg.BanThreshold = true, 1
			cfg.CyberPolicyExcludeFromBanCount = tc.exclude
			raw, err := json.Marshal(cfg)
			require.NoError(t, err)
			values := map[string]string{SettingKeyRiskControlEnabled: "true", SettingKeyContentModerationConfig: string(raw)}
			if tc.disabled {
				values[SettingKeyRiskControlEnabled] = "false"
			}
			if tc.trusted {
				values[SettingKeyCyberPolicyUserAllowlist] = "501"
			}
			repo := &contentModerationTestRepo{}
			user := &User{ID: 501, Role: RoleUser, Status: StatusActive}
			if tc.admin {
				user.Role = RoleAdmin
			}
			users := &contentModerationTestUserRepo{user: user}
			svc := NewContentModerationService(&contentModerationTestSettingRepo{values: values}, repo, nil, nil, users, nil, nil, nil)
			t.Cleanup(svc.Stop)
			svc.RecordOpenAISafetyEvent(context.Background(), OpenAISafetyRecordInput{
				UserID: user.ID, GroupID: &tc.group, LogOnly: tc.logOnly, Model: "gpt-5.4", RequestID: "refusal-scope",
				UpstreamStatus: http.StatusOK, UpstreamType: "refusal", UpstreamCode: "refusal",
			})
			logs := repo.snapshotLogs()
			require.Equal(t, StatusActive, users.user.Status)
			if tc.disabled || tc.group != 12 {
				require.Empty(t, logs)
				return
			}
			require.Len(t, logs, 1)
			require.Equal(t, ContentModerationActionOpenAISafety, logs[0].Action)
			require.Equal(t, tc.expectedCount, logs[0].ViolationCount)
			require.False(t, logs[0].AutoBanned)
			require.False(t, logs[0].EmailSent)
			if tc.trusted || tc.logOnly {
				require.Equal(t, ContentModerationModeCyberLogOnly, logs[0].Mode)
			}
		})
	}
}

func TestOpenAIJSONFormatErrorKeeps400AndNeverIncrementsBanCount(t *testing.T) {
	const message = "Response input messages must contain the word 'json' in some form to use 'text.format' of type 'json_object'."
	for _, fields := range []string{`"type":"invalid_request_error","param":"input",`, `"type":"invalid_request_error",`, ""} {
		for _, passthrough := range []bool{false, true} {
			c, rec := newNonStreamingFailoverContext(t)
			gateway := newNonStreamingFailoverService()
			body := sseTerminalBody("response.failed", `{"type":"response.failed","response":{"id":"resp_synthetic","status":"failed","output":[],"error":{`+fields+`"code":"invalid_prompt","message":"`+message+`"}}}`)
			var err error
			ctx := context.Background()
			if passthrough {
				_, err = gateway.handlePassthroughSSEToJSON(ctx, newNonStreamingSSEResponse(), c, newNonStreamingFailoverAccount(), body, "model", "model")
			} else {
				_, err = gateway.handleSSEToJSON(ctx, newNonStreamingSSEResponse(), c, newNonStreamingFailoverAccount(), body, "model", "model")
			}
			require.Error(t, err)
			require.Equal(t, http.StatusBadRequest, rec.Code)
			require.Contains(t, rec.Body.String(), "invalid_prompt")
			mark := GetOpsOpenAISafety(c)
			require.NotNil(t, mark)
			repo := &contentModerationTestRepo{}
			userRepo := &contentModerationTestUserRepo{user: &User{ID: 42, Role: RoleUser, Status: StatusActive}}
			svc := NewContentModerationService(&contentModerationTestSettingRepo{values: map[string]string{
				SettingKeyRiskControlEnabled:      "true",
				SettingKeyContentModerationConfig: `{"all_groups":true,"auto_ban_enabled":true,"ban_threshold":1}`,
			}}, repo, nil, nil, userRepo, nil, nil, nil)
			t.Cleanup(svc.Stop)
			in := OpenAISafetyRecordInput{UserID: 42, Model: "model", UpstreamStatus: mark.UpstreamStatus, UpstreamType: mark.ErrorType, UpstreamCode: mark.Code, UpstreamMessage: mark.Message}
			svc.RecordOpenAISafetyEvent(ctx, in)
			logs := repo.snapshotLogs()
			require.Len(t, logs, 1)
			require.Equal(t, ContentModerationModeCyberLogOnly, logs[0].Mode)
			require.Zero(t, logs[0].ViolationCount)
			require.Equal(t, StatusActive, userRepo.user.Status)
			in.UpstreamMessage = "Your prompt was flagged as potentially violating our usage policy."
			svc.RecordOpenAISafetyEvent(ctx, in)
			logs = repo.snapshotLogs()
			require.Len(t, logs, 2)
			require.Equal(t, 1, logs[1].ViolationCount)
			require.True(t, logs[1].AutoBanned)
			require.Equal(t, StatusDisabled, userRepo.user.Status)
		}
	}
}
