//go:build unit && !red_old

package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestVideoRelayDiagnosticKeepsOriginalHealthActions(t *testing.T) {
	const marker = "fixture-media-marker"
	escaped := `fixture-\u006dedia-marker`
	for _, tc := range []struct {
		name    string
		status  int
		message string
		count   int64
		custom  bool
	}{
		{"organization", 400, "organization has been disabled", 0, false},
		{"authentication", 401, "authentication failed", 0, false},
		{"billing", 402, "payment required", 0, false},
		{"403-cooldown", 403, "temporary edge rejection", 1, false},
		{"403-disabled", 403, "workspace forbidden", 3, false},
		{"custom", 529, "upstream unavailable", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, material := range []string{"https://fixture.test/" + marker, marker, escaped} {
				body, err := json.Marshal(map[string]any{"error": map[string]string{"message": tc.message + " " + marker}})
				require.NoError(t, err)
				body = []byte(strings.Replace(string(body), marker, material, 1))
				var decisions []bool
				var errorsCount, tempsCount []int
				var actions [][]string
				var until [][]time.Time
				for _, relay := range []bool{false, true} {
					repo := &rateLimitAccountRepoStub{}
					limiter := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
					blocker := &runtimeBlockRecorder{}
					limiter.SetAccountRuntimeBlocker(blocker)
					if tc.count != 0 {
						loadKey403Defaults(t, limiter)
						limiter.SetOpenAI403CounterCache(&openAI403CounterCacheStub{counts: []int64{tc.count}})
					}
					account := &Account{ID: 42, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
					if tc.custom {
						account.Credentials = map[string]any{"custom_error_codes_enabled": true, "custom_error_codes": []any{float64(tc.status)}}
					}
					ctx := context.Background()
					if relay {
						ctx = withVideoRelayDiagnostic(ctx, tc.status, body)
					}
					logs, stop := captureStructuredLog(t)
					decisions = append(decisions, limiter.HandleUpstreamError(ctx, account, tc.status, http.Header{}, body))
					stop()
					switch tc.count {
					case 1:
						require.Equal(t, 1, repo.tempCalls)
						require.Zero(t, repo.setErrorCalls)
					case 3:
						require.Equal(t, 1, repo.setErrorCalls)
						require.Zero(t, repo.tempCalls)
					}
					errorsCount = append(errorsCount, repo.setErrorCalls)
					tempsCount = append(tempsCount, repo.tempCalls)
					actions = append(actions, blocker.reasons)
					until = append(until, blocker.until)
					text := repo.lastErrorMsg + repo.lastTempReason
					recordedRaw := logs.ContainsMessage(marker) || logs.ContainsMessage(escaped) || logs.ContainsFieldValue("error", marker) || logs.ContainsFieldValue("upstream_message", marker)
					if relay {
						require.NotContains(t, text, marker)
						require.NotContains(t, text, escaped)
						require.False(t, recordedRaw)
					} else {
						require.Contains(t, text, marker)
						require.True(t, recordedRaw)
					}
				}
				require.Equal(t, decisions[0], decisions[1])
				require.Equal(t, errorsCount[0], errorsCount[1])
				require.Equal(t, tempsCount[0], tempsCount[1])
				require.Equal(t, actions[0], actions[1])
				require.Len(t, until[1], len(until[0]))
				for i := range until[0] {
					require.WithinDuration(t, until[0][i], until[1][i], 2*time.Second)
				}
			}
		})
	}
}

func TestVideoRelayDiagnosticAccessFastpathAndPoolBreaker(t *testing.T) {
	const marker = "fixture-media-marker"
	access := []byte(`{"error":{"code":"org_suspended","message":"fixture-media-marker"}}`)
	for _, relay := range []bool{false, true} {
		repo := &rateLimitAccountRepoStub{}
		limiter := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
		gateway := &OpenAIGatewayService{rateLimitService: limiter}
		account := &Account{ID: 42, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
		ctx := context.Background()
		if relay {
			ctx = withVideoRelayDiagnostic(ctx, 403, access)
		}
		require.True(t, gateway.handleOpenAIAccountUpstreamError(ctx, account, 403, http.Header{}, access, "fixture"))
		require.Equal(t, 1, repo.setErrorCalls)
		require.True(t, gateway.isOpenAIAccountRuntimeBlocked(account))
		if relay {
			require.NotContains(t, repo.lastErrorMsg, marker)
		} else {
			require.Contains(t, repo.lastErrorMsg, marker)
		}
	}
	encoded, err := json.Marshal(OpenAIAPIKeyHealthBreakerSettings{Enabled: true, WindowMinutes: 1, FailureThreshold: 3, CooldownMinutes: 5})
	require.NoError(t, err)
	body := []byte(`{"error":{"message":"fixture-media-marker"}}`)
	var states []TempUnschedState
	for _, relay := range []bool{false, true} {
		repo := &openAIAPIKeyHealthAccountRepo{}
		cache := &openAIAPIKeyHealthCacheStub{tripped: true}
		limiter := NewRateLimitService(repo, nil, &config.Config{}, nil, cache)
		limiter.SetSettingService(NewSettingService(&openAIAPIKeyHealthSettingRepo{value: string(encoded)}, &config.Config{}))
		limiter.SetOpenAIAPIKeyHealthCache(cache)
		blocker := &openAIAPIKeyHealthRuntimeBlocker{}
		limiter.SetAccountRuntimeBlocker(blocker)
		ctx := context.Background()
		if relay {
			ctx = withVideoRelayDiagnostic(ctx, 502, body)
		}
		require.True(t, limiter.ObserveOpenAIAPIKeyHealthFailure(ctx, openAIHealthPoolAccount(), &UpstreamFailoverError{StatusCode: 502, ResponseBody: body}))
		require.Equal(t, 1, cache.recordCalls)
		require.Equal(t, 1, cache.setCalls)
		require.Equal(t, 1, repo.setCalls)
		require.Equal(t, 1, blocker.calls)
		var state TempUnschedState
		require.NoError(t, json.Unmarshal([]byte(repo.reason), &state))
		if relay {
			require.NotContains(t, state.ErrorMessage, marker)
		} else {
			require.Contains(t, state.ErrorMessage, marker)
		}
		states = append(states, state)
	}
	require.Equal(t, states[0].StatusCode, states[1].StatusCode)
	require.Equal(t, states[0].TriggerCount, states[1].TriggerCount)
	require.Equal(t, states[0].TriggerThreshold, states[1].TriggerThreshold)
	require.Equal(t, states[0].TriggerWindowMinutes, states[1].TriggerWindowMinutes)
	require.Equal(t, states[0].MatchedKeyword, states[1].MatchedKeyword)
	require.Equal(t, states[0].RuleIndex, states[1].RuleIndex)
	require.Equal(t, states[0].UntilUnix-states[0].TriggeredAtUnix, states[1].UntilUnix-states[1].TriggeredAtUnix)
}

func TestVideoRelayDiagnosticTempRuleAndOps(t *testing.T) {
	body := []byte(`{"error":{"message":"upstream unavailable fixture-media-marker"}}`)
	var states []TempUnschedState
	for _, relay := range []bool{false, true} {
		repo := &tempUnschedScopeRepoStub{}
		limiter := &RateLimitService{accountRepo: repo}
		ctx := context.Background()
		if relay {
			ctx = withVideoRelayDiagnostic(ctx, 503, body)
		}
		require.True(t, limiter.HandleTempUnschedulable(ctx, newTempUnschedScopeAccount(TempUnschedScopeAccount, nil), 503, body, "fixture"))
		require.Len(t, repo.tempReasons, 1)
		var state TempUnschedState
		require.NoError(t, json.Unmarshal([]byte(repo.tempReasons[0]), &state))
		if relay {
			require.NotContains(t, state.ErrorMessage, "fixture-media-marker")
		} else {
			require.Contains(t, state.ErrorMessage, "fixture-media-marker")
		}
		states = append(states, state)
	}
	require.Equal(t, states[0].StatusCode, states[1].StatusCode)
	require.Equal(t, states[0].RuleIndex, states[1].RuleIndex)
	require.Equal(t, states[0].MatchedKeyword, states[1].MatchedKeyword)
	require.Equal(t, states[0].Scope, states[1].Scope)
	require.Equal(t, states[0].UntilUnix-states[0].TriggeredAtUnix, states[1].UntilUnix-states[1].TriggeredAtUnix)
	service := NewVideoRelayService(nil, &OpenAIGatewayService{}, nil)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/videos", nil)
	service.recordUpstreamError(context.Background(), c, &videoRelayRoute{account: &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}}, &http.Response{StatusCode: 503, Header: http.Header{}}, body, "fixture", "http_error")
	require.NotEmpty(t, c.GetString(OpsUpstreamErrorMessageKey))
	require.NotContains(t, c.GetString(OpsUpstreamErrorMessageKey), "fixture-media-marker")
	events, ok := c.Get(OpsUpstreamErrorsKey)
	require.True(t, ok)
	raw, err := json.Marshal(events)
	require.NoError(t, err)
	require.Contains(t, string(raw), "Video upstream HTTP 503")
	require.NotContains(t, string(raw), "fixture-media-marker")
}

func TestVideoRelayConfirmedFailureDetailsOnlyAfterRefund(t *testing.T) {
	body := []byte(`{"id":"fixture-task","status":"failed","error":{"message":"total reference video duration exceeds output duration"}}`)
	reply, err := parseVideoRelayReply(body, "fixture-task")
	require.NoError(t, err)
	require.Equal(t, VideoRelayStatusFailed, reply.Status)
	message := videoRelayConfirmedFailure(reply.FailureDetail, VideoRelayUpstreamFailed)
	task := &VideoRelayTask{FailureReason: VideoRelayUpstreamFailed, ErrorMessage: message, BillingState: VideoRelayHeld}
	require.NotEqual(t, message, VideoRelayTaskFailureMessage(task))
	task.BillingState = VideoRelayRefunded
	require.Equal(t, message, VideoRelayTaskFailureMessage(task))
	require.Contains(t, message, "参考视频总时长超过输出时长")
}

func TestVideoRelayFixedDetailsThroughSenderCustomerLookupAndTracker(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			w.Header().Set("X-Oneapi-Request-Id", "fixture-request")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"内容数量超过限制（上限：12），fixture-media-marker"}}`)
		} else {
			_, _ = io.WriteString(w, `{"id":"fixture-task","status":"failed","fail_reason":"内容数量超过限制（上限：9），fixture-media-marker"}`)
		}
	}))
	defer server.Close()
	cfg := &config.Config{}
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	cfg.Security.URLAllowlist.AllowPrivateHosts = true
	makeTask := func() *VideoRelayTask {
		return &VideoRelayTask{TaskID: "video_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", UserID: 1, APIKeyID: 2, Seconds: 5, Resolution: "480p", UpstreamModel: "fixture-video"}
	}
	t.Run("sender", func(t *testing.T) {
		collection, err := canonicalVideoRelayCollectionURL(server.URL)
		require.NoError(t, err)
		route := &videoRelayRoute{collection: collection, bearer: "fixture", account: &Account{ID: 51, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}}
		store := &videoRelaySubmissionStore{}
		svc := NewVideoRelayService(store, &OpenAIGatewayService{cfg: cfg, httpUpstream: videoRelayTestTransport{client: server.Client()}}, nil)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/v1/videos", nil)
		result, failure := runVideoRelayUnitQueued(t, svc, c, VideoRelayRequest{Prompt: "fixture"}, route, makeTask(), nil)
		require.Nil(t, failure)
		require.Equal(t, VideoRelayRefunded, result.BillingState)
		require.Equal(t, VideoRelayUpstreamRejected, result.FailureReason)
		require.Contains(t, VideoRelayTaskFailureMessage(result), "上限：12")
		require.NotContains(t, result.ErrorMessage, "fixture-media-marker")
	})
	for _, tracking := range []bool{false, true} {
		t.Run(map[bool]string{false: "customer lookup", true: "tracker"}[tracking], func(t *testing.T) {
			account := &Account{ID: 51, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": server.URL, "api_key": "fixture"}}
			gateway := &OpenAIGatewayService{cfg: cfg, accountRepo: &videoRelayIdentityAccounts{account: account}, httpUpstream: videoRelayTestTransport{client: server.Client()}}
			route, err := gateway.videoRelayRoute(account)
			require.NoError(t, err)
			task := makeTask()
			now := time.Now()
			task.AccountID = account.ID
			task.SiteFingerprint = route.site
			task.CredentialFingerprint = route.credential
			task.RouteFingerprint = route.fingerprint
			task.Status = VideoRelayStatusQueued
			task.BillingState = VideoRelayHeld
			task.UpstreamTaskID = "fixture-task"
			task.SentAt = &now
			task.CreatedAt = now
			task.TrackingStartedAt = now
			store := &videoRelaySubmissionStore{task: *task}
			svc := NewVideoRelayService(store, gateway, nil)
			if tracking {
				NewVideoRelayTracker(svc).ProcessClaim(context.Background(), task)
			} else {
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = httptest.NewRequest("GET", "/v1/videos/"+task.TaskID, nil)
				current, failure := svc.Lookup(c, &APIKey{ID: task.APIKeyID, UserID: task.UserID}, task.TaskID)
				require.Nil(t, failure)
				require.Equal(t, VideoRelayRefunded, current.BillingState)
			}
			require.Equal(t, VideoRelayRefunded, store.task.BillingState)
			require.Equal(t, VideoRelayUpstreamFailed, store.task.FailureReason)
			require.Contains(t, VideoRelayTaskFailureMessage(&store.task), "上限：9")
			require.NotContains(t, store.task.ErrorMessage, "fixture-media-marker")
		})
	}
}

func TestVideoRelayFixedFailureClassification(t *testing.T) {
	for _, fixture := range []struct{ message, detail string }{
		{"total reference video duration exceeds output duration", videoRelayFailureDetails[0]},
		{"requested resolution is not supported", videoRelayFailureDetails[1]},
		{"reference material could not be retrieved", videoRelayFailureDetails[2]},
		{"the prompt was rejected", videoRelayFailureDetails[3]},
		{"content review did not pass", videoRelayFailureDetails[4]},
		{"upstream stopped", ""},
		{"output video download failed", ""},
		{"prompt rejected and content moderation failed", ""},
	} {
		raw, err := json.Marshal(map[string]any{"error": map[string]string{"message": fixture.message}})
		require.NoError(t, err)
		require.Equal(t, fixture.detail, classifyVideoRelayFailure(raw))
	}
}
