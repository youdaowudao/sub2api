package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// The input oracle is the test-only copy of the former extractor. The actual
// Check still runs the complete original policy, storage and metric paths.
// No external engine or real account is involved.
func TestOfficialAuditCheckPreservesExistingContracts(t *testing.T) {
	const marker = "fixture-category-marker"
	const userID = int64(1234)
	imageBody := []byte(`{"messages":[{"role":"user","content":[{"type":"text","text":"  Describe these colored cups.  "},{"type":"image_url","image_url":{"url":"data:image/png;base64,AA=="}},{"type":"image_url","image_url":{"url":"data:image/png;base64,AQ=="}}]}]}`)
	textBody := []byte(`{"messages":[{"role":"user","content":"  A green cup.  "}]}`)
	markerBody := []byte(`{"messages":[{"role":"user","content":"A picture labeled fixture-category-marker."}]}`)
	cases := []struct {
		name          string
		body          []byte
		mode          string
		keywordMode   string
		score         float64
		preHash       bool
		recordNonHits bool
		wantCalls     int
		wantLog       bool
		wantFlag      bool
		wantBlock     bool
		wantAction    string
	}{
		{"mixed_media", imageBody, ContentModerationModePreBlock, ContentModerationKeywordModeKeywordAndAPI, .01, true, true, 1, true, false, false, ContentModerationActionAllow},
		{"mixed_media_flagged", imageBody, ContentModerationModePreBlock, ContentModerationKeywordModeKeywordAndAPI, .99, true, true, 1, true, true, true, ContentModerationActionBlock},
		{"mixed_text", textBody, ContentModerationModePreBlock, ContentModerationKeywordModeKeywordAndAPI, .01, false, false, 1, false, false, false, ContentModerationActionAllow},
		{"local_keyword", markerBody, ContentModerationModePreBlock, ContentModerationKeywordModeKeywordAndAPI, .01, true, true, 0, true, true, true, ContentModerationActionKeywordBlock},
		{"keyword_only", markerBody, ContentModerationModePreBlock, ContentModerationKeywordModeKeywordOnly, .01, true, true, 0, true, true, true, ContentModerationActionKeywordBlock},
		{"api_only", textBody, ContentModerationModePreBlock, ContentModerationKeywordModeAPIOnly, .01, true, true, 1, true, false, false, ContentModerationActionAllow},
		{"observe", textBody, ContentModerationModeObserve, ContentModerationKeywordModeKeywordAndAPI, .01, true, true, 1, true, false, false, ContentModerationActionAllow},
		{"existing_sampling", textBody, ContentModerationModePreBlock, ContentModerationKeywordModeKeywordAndAPI, .01, true, true, 1, true, false, false, ContentModerationActionAllow},
		{"existing_record_only_profile", textBody, ContentModerationModePreBlock, ContentModerationKeywordModeKeywordAndAPI, .01, true, true, 1, true, false, false, ContentModerationActionAllow},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var requests []moderationAPIRequest
			var decodeErr error
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req moderationAPIRequest
				err := json.NewDecoder(r.Body).Decode(&req)
				mu.Lock()
				requests = append(requests, req)
				if err != nil {
					decodeErr = err
				}
				mu.Unlock()
				_ = json.NewEncoder(w).Encode(moderationAPIResponse{Results: []moderationAPIResult{{CategoryScores: map[string]float64{"sexual": tc.score}}}})
			}))
			defer server.Close()

			cfg := defaultContentModerationConfig()
			cfg.Enabled = true
			cfg.Mode = tc.mode
			cfg.KeywordBlockingMode = tc.keywordMode
			cfg.BlockedKeywords = []string{marker}
			cfg.BaseURL = server.URL
			cfg.APIKeys = []string{"sk-test-synthetic"}
			cfg.PreHashCheckEnabled = tc.preHash
			cfg.RecordNonHits = tc.recordNonHits
			cfg.SampleRate = 100
			protocol := ContentModerationProtocolOpenAIChat
			oldContent := legacyAuditExtractInput(protocol, tc.body)
			legacyAuditNormalizeInput(&oldContent)
			oldKeyword := legacyAuditExtractKeywordText(protocol, tc.body)
			if tc.name == "existing_sampling" {
				cfg.SampleRate = 50
				// The fixture is fixed; the old deterministic input digest is
				// the oracle for the unchanged admission calculation.
				if !cfg.shouldSample(oldContent.Hash()) {
					tc.wantCalls = 0
					tc.wantLog = false
				}
			}
			cfg.AutoBanEnabled = true
			cfg.BanThreshold = 1
			cfg.EmailOnHit = false
			cfg.BlockStatus = http.StatusConflict
			cfg.BlockMessage = "synthetic policy decision"
			rawConfig, err := json.Marshal(cfg)
			require.NoError(t, err)
			repo := &contentModerationTestRepo{}
			cache := &contentModerationTestHashCache{}
			users := &contentModerationTestUserRepo{user: &User{ID: userID, Role: RoleUser, Status: StatusActive}}
			invalidator := &contentModerationTestAuthCacheInvalidator{}
			settings := map[string]string{
				SettingKeyRiskControlEnabled:      "true",
				SettingKeyContentModerationConfig: string(rawConfig),
			}
			wantLogMode := tc.mode
			if tc.name == "existing_record_only_profile" {
				settings[SettingKeyCyberPolicyUserAllowlist] = "1234"
				wantLogMode = ContentModerationModeRiskControlLogOnly
			}
			svc := NewContentModerationService(&contentModerationTestSettingRepo{values: settings}, repo, cache, nil, users, nil, invalidator, nil)
			// Stop is compatible with the old-side assembly. Every expected log
			// is awaited before reading the associated asynchronous side effects.
			t.Cleanup(func() { stopContentModerationForTest(svc) })
			decision, err := svc.Check(context.Background(), ContentModerationCheckInput{
				RequestID: "synthetic-" + tc.name, UserID: userID, APIKeyID: 4321,
				Endpoint: "/v1/chat/completions", Provider: "openai", Model: "synthetic-model",
				Protocol: protocol, Body: tc.body,
			})
			require.NoError(t, err)
			require.NotNil(t, decision)
			require.Equal(t, !tc.wantBlock, decision.Allowed)
			require.Equal(t, tc.wantBlock, decision.Blocked)
			require.Equal(t, tc.wantFlag, decision.Flagged)
			require.Equal(t, tc.wantAction, decision.Action)
			if tc.wantBlock {
				require.Equal(t, cfg.BlockStatus, decision.StatusCode)
				require.Equal(t, cfg.BlockMessage, decision.Message)
			}
			if tc.wantAction == ContentModerationActionKeywordBlock {
				require.Equal(t, contentModerationKeywordCategory, decision.HighestCategory)
				require.Equal(t, float64(1), decision.HighestScore)
				require.Equal(t, map[string]float64{contentModerationKeywordCategory: 1}, decision.CategoryScores)
			} else if tc.wantCalls > 0 && tc.mode == ContentModerationModePreBlock {
				require.Equal(t, "sexual", decision.HighestCategory)
				require.Equal(t, tc.score, decision.HighestScore)
				require.Equal(t, map[string]float64{"sexual": tc.score}, decision.CategoryScores)
			}
			if tc.wantLog {
				log := requireContentModerationLogCount(t, repo, 1)[0]
				require.Equal(t, "synthetic-"+tc.name, log.RequestID)
				require.NotNil(t, log.UserID)
				require.Equal(t, userID, *log.UserID)
				require.Equal(t, wantLogMode, log.Mode)
				require.Equal(t, tc.wantAction, log.Action)
				require.Equal(t, tc.wantFlag, log.Flagged)
				if tc.wantAction == ContentModerationActionKeywordBlock {
					require.Equal(t, oldKeyword, log.InputExcerpt)
					require.Equal(t, marker, log.MatchedKeyword)
					require.Equal(t, contentModerationKeywordCategory, log.HighestCategory)
					require.Equal(t, map[string]float64{contentModerationKeywordCategory: 1}, log.CategoryScores)
					require.Nil(t, log.UpstreamLatencyMS)
				} else {
					require.Equal(t, oldContent.ExcerptText(), log.InputExcerpt)
					require.Equal(t, "sexual", log.HighestCategory)
					require.Equal(t, tc.score, log.HighestScore)
					require.Equal(t, map[string]float64{"sexual": tc.score}, log.CategoryScores)
					require.NotNil(t, log.UpstreamLatencyMS)
				}
				if tc.wantFlag {
					require.Equal(t, 1, log.ViolationCount)
					require.True(t, log.AutoBanned)
					require.Len(t, users.updated, 1)
					require.Equal(t, StatusDisabled, users.updated[0].Status)
					require.Equal(t, []int64{userID}, invalidator.userIDs)
				} else {
					require.Zero(t, log.ViolationCount)
					require.False(t, log.AutoBanned)
				}
			} else {
				require.Empty(t, repo.snapshotLogs())
			}
			if !tc.wantFlag {
				require.Empty(t, users.updated)
				require.Empty(t, invalidator.userIDs)
			}
			if tc.preHash && tc.wantAction != ContentModerationActionKeywordBlock {
				require.Equal(t, []string{oldContent.Hash()}, cache.snapshotChecked())
			} else {
				require.Empty(t, cache.snapshotChecked())
			}
			if tc.wantAction == ContentModerationActionBlock {
				require.Equal(t, []string{oldContent.Hash()}, requireRecordedHashCount(t, cache, 1))
			} else {
				require.Empty(t, cache.snapshotRecorded())
			}
			status, err := svc.GetStatus(context.Background())
			require.NoError(t, err)
			require.Zero(t, status.PreBlockActive)
			require.Zero(t, status.PreBlockErrors)
			if tc.mode == ContentModerationModePreBlock {
				require.Equal(t, int64(1), status.PreBlockChecked)
				if tc.wantBlock {
					require.Equal(t, int64(1), status.PreBlockBlocked)
					require.Zero(t, status.PreBlockAllowed)
				} else {
					require.Zero(t, status.PreBlockBlocked)
					require.Equal(t, int64(1), status.PreBlockAllowed)
				}
			} else {
				require.Zero(t, status.PreBlockChecked)
			}
			mu.Lock()
			gotRequests := append([]moderationAPIRequest(nil), requests...)
			gotErr := decodeErr
			mu.Unlock()
			require.NoError(t, gotErr)
			require.Len(t, gotRequests, tc.wantCalls)
			if tc.wantCalls > 0 {
				require.Equal(t, cfg.Model, gotRequests[0].Model)
				assertOfficialAuditEngineInput(t, oldContent, gotRequests[0].Input)
			}
		})
	}
}

func assertOfficialAuditEngineInput(t *testing.T, expected ContentModerationInput, got any) {
	t.Helper()
	actual, err := json.Marshal(got)
	require.NoError(t, err)
	if len(expected.Images) <= maxContentModerationInputImages {
		want, err := json.Marshal(expected.ModerationInput())
		require.NoError(t, err)
		require.JSONEq(t, string(want), string(actual))
		return
	}
	// Existing image selection is deliberately non-deterministic. Compare
	// the intact candidate set via the hash oracle and validate the actual
	// chosen image against that set, rather than sampling the oracle again.
	var parts []moderationAPIInputPart
	require.NoError(t, json.Unmarshal(actual, &parts))
	require.Len(t, parts, maxContentModerationInputImages+1)
	require.Equal(t, "text", parts[0].Type)
	require.Equal(t, expected.Text, parts[0].Text)
	for _, part := range parts[1:] {
		require.Equal(t, "image_url", part.Type)
		require.NotNil(t, part.ImageURL)
		require.Contains(t, expected.Images, part.ImageURL.URL)
	}
}
