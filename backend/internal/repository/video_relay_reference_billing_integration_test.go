//go:build integration && !red_old

package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestVideoRelayReferencePriceAndCostSnapshotRealQueueLifecycle(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, 0)
	var posts atomic.Int32
	type wireRequest struct {
		Model, Prompt, Seconds, Resolution string
		Videos                             []string
		PreviousVideo                      *struct {
			URL string `json:"video_url"`
		} `json:"previous_video"`
		MuteVoice *bool `json:"mute_voice"`
	}
	bodies := make(chan wireRequest, 3)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body wireRequest
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&body) != nil {
			http.Error(w, "unexpected fixture request", http.StatusBadRequest)
			return
		}
		seq := posts.Add(1)
		bodies <- body
		if body.Prompt == "reference failure" {
			_, _ = fmt.Fprintf(w, `{"id":"ref-pricing-%d","status":"failed","error":{"message":"content review failed"}}`, seq)
			return
		}
		_, _ = fmt.Fprintf(w, `{"id":"ref-pricing-%d","status":"completed","delivery_status":"ready"}`, seq)
	}))
	t.Cleanup(provider.Close)
	setupVideoRelayAuditRoute(t, task, provider.URL, "reference-pricing-fixture")
	_, err := integrationDB.ExecContext(ctx, `UPDATE users SET concurrency=4 WHERE id=$1`, task.UserID)
	require.NoError(t, err)
	client := testEntClient(t)
	accounts := NewAccountRepository(client, integrationDB, nil)
	account, err := accounts.GetByID(ctx, task.AccountID)
	require.NoError(t, err)
	settings := account.Credentials[service.OpenAIVideoRelayCredentialsKey].(map[string]any)
	settings["reference_format"] = "arrays"
	settings["reference_limits"] = map[string]any{
		"max_videos": 1, "max_total": 2, "reference_resolutions": []string{"480p"},
		"allow_previous_video": true, "allow_mute_voice": true,
	}
	noReferenceCost, exactReferenceCost, wildcardReferenceCost := 0.0, 0.7, 0.9
	costRows := []service.VideoRelayPriceRule{
		{Resolution: "480p", MinSeconds: 5, MaxSeconds: 5, Unit: service.VideoRelayPricePerItem, Price: &noReferenceCost},
		{MinSeconds: 5, MaxSeconds: 5, Unit: service.VideoRelayPricePerItem, Price: &wildcardReferenceCost, HasReferenceVideo: true},
		{Resolution: "480p", MinSeconds: 5, MaxSeconds: 5, Unit: service.VideoRelayPricePerItem, Price: &exactReferenceCost, HasReferenceVideo: true},
	}
	settings["cost_rules"] = costRows
	require.NoError(t, service.NormalizeOpenAIVideoRelayCredentials(account.Platform, account.Type, account.Credentials))
	require.NoError(t, accounts.Update(ctx, account))
	groups := NewGroupRepository(client, integrationDB)
	group, err := groups.GetByID(ctx, task.GroupID)
	require.NoError(t, err)
	group.VideoRateMultiplier = 2
	require.NoError(t, groups.Update(ctx, group))
	key, err := NewAPIKeyRepository(client, integrationDB).GetByID(ctx, task.APIKeyID)
	require.NoError(t, err)
	repo := NewVideoRelayRepository(integrationDB)
	h := newVideoRelayAuditRouter(t, integrationDB, repo)
	const noRef = `{"model":"video-public","prompt":"plain success","seconds":5,"resolution":"480p","previous_video":{"video_url":"https://example.invalid/previous.mp4"},"mute_voice":false}`
	const ref = `{"model":"video-public","prompt":"reference success","seconds":5,"resolution":"480p","videos":["https://example.invalid/reference.mp4"],"previous_video":{"video_url":"https://example.invalid/previous.mp4"},"mute_voice":true}`
	const failRef = `{"model":"video-public","prompt":"reference failure","seconds":5,"resolution":"480p","videos":["https://example.invalid/reference.mp4"]}`
	// Old price cards do not become a price for the new true condition.
	denied := videoRelayAuditRequest(h, key.Key, http.MethodPost, "/v1/videos", ref)
	require.Equal(t, http.StatusBadRequest, denied.Code, denied.Body.String())
	var orderCount int
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM video_relay_tasks WHERE user_id=$1`, task.UserID).Scan(&orderCount))
	require.Zero(t, orderCount)
	assertVideoRelayFunds(t, integrationDB, task, 10, 0, 0)
	require.Zero(t, posts.Load())

	noRefPrice, truePrice, wildcardTruePrice := 0.2, 0.3, 4.0
	group.ModelPricing[0].PerRequestPrice = nil
	group.ModelPricing[0].VideoRules = []service.VideoRelayPriceRule{
		{Resolution: "480p", MinSeconds: 5, MaxSeconds: 5, Unit: service.VideoRelayPricePerSecond, Price: &noRefPrice},
		{MinSeconds: 5, MaxSeconds: 5, Unit: service.VideoRelayPricePerItem, Price: &wildcardTruePrice, HasReferenceVideo: true},
		{Resolution: "480p", MinSeconds: 5, MaxSeconds: 5, Unit: service.VideoRelayPricePerSecond, Price: &truePrice, HasReferenceVideo: true},
	}
	require.NoError(t, groups.Update(ctx, group))
	// Fresh auth cache sees the actual persisted new card, not a manually
	// injected price or an old key snapshot.
	h = newVideoRelayAuditRouter(t, integrationDB, repo)
	cases := []struct {
		request             string
		actual, total, cost float64
		balance, frozen     float64
		result              string
		response            *httptest.ResponseRecorder
		accepted            *service.VideoRelayTask
	}{
		{request: noRef, actual: 2, total: 1, cost: 0, balance: 8, frozen: 2, result: service.VideoRelayCharged},
		{request: ref, actual: 3, total: 1.5, cost: 0.7, balance: 5, frozen: 5, result: service.VideoRelayCharged},
		{request: failRef, actual: 3, total: 1.5, cost: 0.7, balance: 2, frozen: 8, result: service.VideoRelayRefunded},
	}
	checkSnapshot := func(accepted *service.VideoRelayTask, actual, total, cost float64) {
		t.Helper()
		require.Equal(t, task.Model, accepted.Model)
		require.Equal(t, task.UpstreamModel, accepted.UpstreamModel)
		require.Equal(t, task.AccountID, accepted.AccountID)
		require.Equal(t, 5, accepted.Seconds)
		require.Equal(t, "480p", accepted.Resolution)
		require.Equal(t, actual, accepted.HoldAmount)
		require.Equal(t, total, accepted.TotalCost)
		require.Equal(t, 2.0, accepted.RateMultiplier)
		require.NotNil(t, accepted.UpstreamCost)
		require.Equal(t, cost, *accepted.UpstreamCost)
	}
	for i := range cases {
		c := &cases[i]
		c.response = videoRelayAuditRequest(h, key.Key, http.MethodPost, "/v1/videos", c.request)
		id := inlineAcceptedID(t, c.response)
		c.accepted, err = repo.Get(ctx, id, task.UserID, task.APIKeyID)
		require.NoError(t, err)
		checkSnapshot(c.accepted, c.actual, c.total, c.cost)
		require.Equal(t, service.VideoRelayHeld, c.accepted.BillingState)
		assertVideoRelayFunds(t, integrationDB, *c.accepted, c.balance, c.frozen, 0)
	}
	require.Zero(t, posts.Load(), "durable admission does not POST")

	// Remove the true selling tier entirely, change the false tier and
	// multiplier, and change both estimated costs before any sender starts.
	// The accepted orders must use their original price/cost snapshots.
	changedPrice := 1.5
	group.ModelPricing[0].VideoRules = []service.VideoRelayPriceRule{{Resolution: "480p", MinSeconds: 5, MaxSeconds: 5, Unit: service.VideoRelayPricePerItem, Price: &changedPrice}}
	group.VideoRateMultiplier = 5
	require.NoError(t, groups.Update(ctx, group))
	account, err = accounts.GetByID(ctx, task.AccountID)
	require.NoError(t, err)
	settings = account.Credentials[service.OpenAIVideoRelayCredentialsKey].(map[string]any)
	changedNoRefCost, changedRefCost := 4.0, 6.0
	settings["cost_rules"] = []service.VideoRelayPriceRule{
		{Resolution: "480p", MinSeconds: 5, MaxSeconds: 5, Unit: service.VideoRelayPricePerItem, Price: &changedNoRefCost},
		{Resolution: "480p", MinSeconds: 5, MaxSeconds: 5, Unit: service.VideoRelayPricePerItem, Price: &changedRefCost, HasReferenceVideo: true},
	}
	require.NoError(t, service.NormalizeOpenAIVideoRelayCredentials(account.Platform, account.Type, account.Credentials))
	require.NoError(t, accounts.Update(ctx, account))
	freshDB := videoRelayIndependentDB(t)
	freshRepo := NewVideoRelayRepository(freshDB)
	h = newVideoRelayAuditRouter(t, freshDB, freshRepo)
	scopedCtx := adminaccess.WithPrincipal(ctx, &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{GroupIDs: []int64{task.GroupID}, AccountTypes: []string{"apikey"}, Platforms: []string{"openai"}, Permissions: []string{"video_tasks.read", "video_tasks.charge_check"}}}}})
	chargeTransport := &chargeCheckIntegrationHTTP{ratio: `{"success":true,"data":{"quota_per_unit":1,"quota_display_type":"USD"}}`}
	chargeRelay := service.NewVideoRelayService(freshRepo, newTrackingVideoRelayFixtureGateway(t, accounts, trackingVideoRelayFixtureOptions{upstream: chargeTransport}), nil)
	for i, c := range cases {
		if i == 1 {
			// Changing the ordinary-reference price to dynamic billing after
			// admission must not alter the frozen continuation order.
			dynamicReferencePrice := 0.5
			group.ModelPricing[0].VideoRules = append(group.ModelPricing[0].VideoRules, service.VideoRelayPriceRule{
				Resolution: "480p", MinSeconds: 5, MaxSeconds: 5, Unit: service.VideoRelayPricePerSecond, Price: &changedPrice,
				HasReferenceVideo: true, ReferenceBillingMode: service.VideoRelayReferenceSecondsMode, ReferencePrice: &dynamicReferencePrice,
			})
			require.NoError(t, groups.Update(ctx, group))
		}
		h.sendAccepted(t, c.response)
		current, err := freshRepo.Get(ctx, c.accepted.TaskID, task.UserID, task.APIKeyID)
		require.NoError(t, err)
		checkSnapshot(current, c.actual, c.total, c.cost)
		require.Equal(t, c.result, current.BillingState)
		require.Len(t, bodies, 1, "exactly one provider POST for each authorized order")
		body := <-bodies
		require.Equal(t, task.UpstreamModel, body.Model)
		require.Equal(t, "5", body.Seconds)
		require.Equal(t, "480p", body.Resolution)
		if i == 0 {
			require.Empty(t, body.Videos)
		} else {
			require.Equal(t, []string{"https://example.invalid/reference.mp4"}, body.Videos)
		}
		if i < 2 {
			require.NotNil(t, body.PreviousVideo)
			require.Equal(t, "https://example.invalid/previous.mp4", body.PreviousVideo.URL)
			require.NotNil(t, body.MuteVoice)
			require.Equal(t, i == 1, *body.MuteVoice)
		} else {
			require.Nil(t, body.PreviousVideo)
			require.Nil(t, body.MuteVoice)
		}
		if c.result == service.VideoRelayCharged {
			var cost, actual, total, multiplier float64
			require.NoError(t, freshDB.QueryRowContext(ctx, `SELECT account_stats_cost, actual_cost,total_cost,rate_multiplier FROM usage_logs WHERE request_id=$1 AND api_key_id=$2`, current.UsageRequestID(), current.APIKeyID).Scan(&cost, &actual, &total, &multiplier))
			require.Equal(t, c.cost, cost)
			require.Equal(t, c.actual, actual)
			require.Equal(t, c.total, total)
			require.Equal(t, 2.0, multiplier)
			assertVideoRelayFunds(t, freshDB, *current, 2, 6-float64(i)*3, 1)
		} else {
			require.Equal(t, service.VideoRelayUpstreamFailed, current.FailureReason)
			require.Contains(t, service.VideoRelayTaskFailureMessage(current), "内容审核未通过")
			require.Contains(t, service.VideoRelayTaskFailureMessage(current), "冻结金额已退回")
			assertVideoRelayFunds(t, freshDB, *current, 5, 0, 0)
		}
		// Verify the actual sent order, not a local validation rejection or another route.
		scopedRow, err := freshRepo.(*videoRelayRepository).GetScopedVideoTask(scopedCtx, current.TaskID, false)
		require.NoError(t, err)
		require.Equal(t, task.AccountID, scopedRow.AccountID)
		require.Equal(t, task.GroupID, scopedRow.GroupID)
		require.Equal(t, task.UpstreamModel, scopedRow.UpstreamModel)
		require.Equal(t, c.result, scopedRow.BillingState)
		require.NotNil(t, scopedRow.SentAt)
		if c.result == service.VideoRelayRefunded {
			require.Equal(t, c.actual, scopedRow.RefundedAmount)
			require.Contains(t, scopedRow.FailureMessage, "内容审核未通过")
		} else {
			require.Equal(t, c.actual, scopedRow.ChargedAmount)
		}
		require.NotEmpty(t, current.UpstreamTaskID)
		chargeTransport.log = fmt.Sprintf(`{"success":true,"data":[{"type":2,"quota":%d,"model_name":%q,"other":{"task_id":%q,"request_path":"/v1/videos"}}]}`, i+1, current.UpstreamModel, current.UpstreamTaskID)
		beforeCheck := chargeCheckBusinessJSON(t, current.TaskID)
		checked, err := chargeRelay.CheckUpstreamCharge(scopedCtx, current.TaskID)
		require.NoError(t, err)
		require.Equal(t, "confirmed", checked.Outcome)
		require.False(t, checked.Risk)
		require.Equal(t, fmt.Sprint(i+1), checked.UpstreamChargeCheck.Quota)
		scopedRow, err = freshRepo.(*videoRelayRepository).GetScopedVideoTask(scopedCtx, current.TaskID, false)
		require.NoError(t, err)
		require.Equal(t, fmt.Sprint(i+1), scopedRow.UpstreamChargeCheck.Quota)
		require.JSONEq(t, beforeCheck, chargeCheckBusinessJSON(t, current.TaskID))
	}
	require.EqualValues(t, 3, posts.Load())
	group.ModelPricing[0].VideoRules = group.ModelPricing[0].VideoRules[:1]
	require.NoError(t, groups.Update(ctx, group))
	h = newVideoRelayAuditRouter(t, freshDB, freshRepo)
	denied = videoRelayAuditRequest(h, key.Key, http.MethodPost, "/v1/videos", ref)
	require.Equal(t, http.StatusBadRequest, denied.Code, denied.Body.String(), "new false-only rules likewise cannot price an actual reference video")
	require.NoError(t, freshDB.QueryRowContext(ctx, `SELECT count(*) FROM video_relay_tasks WHERE user_id=$1`, task.UserID).Scan(&orderCount))
	require.Equal(t, 3, orderCount)
	require.EqualValues(t, 3, posts.Load())
	assertVideoRelayFunds(t, freshDB, *cases[2].accepted, 5, 0, 0)
}

// Observe both actual Reserve attempts, including the rejected candidate's
// ID and bytes, without changing any of the repository's decisions or writes.
type videoRelayFormatReserveAttempt struct {
	id        string
	accountID int64
	manifest  []byte
	err       error
}
type videoRelayFormatReserveProbe struct {
	service.VideoRelayRepository
	service.VideoRelayQueueRepository
	attempts []videoRelayFormatReserveAttempt
}

func (p *videoRelayFormatReserveProbe) Reserve(ctx context.Context, candidate *service.VideoRelayTask) error {
	attempt := videoRelayFormatReserveAttempt{id: candidate.TaskID, accountID: candidate.AccountID, manifest: append([]byte(nil), candidate.QueuedPayload...)}
	attempt.err = p.VideoRelayRepository.Reserve(ctx, candidate)
	p.attempts = append(p.attempts, attempt)
	return attempt.err
}

func TestVideoRelayReferenceFormatFollowsRealQueueReselection(t *testing.T) {
	ctx := context.Background()
	const link = "https://example.invalid/reference.png"
	for _, tc := range []struct{ first, selected string }{
		{service.VideoRelayReferenceArrays, service.VideoRelayReferenceFrames},
		{service.VideoRelayReferenceFrames, service.VideoRelayReferenceArrays},
	} {
		t.Run(tc.first+"_to_"+tc.selected, func(t *testing.T) {
			task := newVideoRelayTask(t, 10, 0)
			upstreamID := "reselected-" + task.TaskID
			type observedPost struct {
				body          map[string]json.RawMessage
				authorization string
			}
			seen := make(chan observedPost, 2)
			var posts atomic.Int32
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]json.RawMessage
				if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&body) != nil {
					http.Error(w, "unexpected fixture request", http.StatusBadRequest)
					return
				}
				posts.Add(1)
				seen <- observedPost{body: body, authorization: r.Header.Get("Authorization")}
				_, _ = fmt.Fprintf(w, `{"id":"%s","status":"completed","delivery_status":"ready"}`, upstreamID)
			}))
			defer provider.Close()
			setupVideoRelayAuditRoute(t, task, provider.URL, "format-first-fixture")
			// Reuse the actual personal pending limit to make the first queue
			// definitively reject admission. No fake error or weakened limit.
			_, err := integrationDB.ExecContext(ctx, `UPDATE users SET concurrency=1 WHERE id=$1`, task.UserID)
			require.NoError(t, err)
			client := testEntClient(t)
			accounts := NewAccountRepository(client, integrationDB, nil)
			credentials := func(key, format string) map[string]any {
				creds := map[string]any{"base_url": provider.URL, "api_key": key, "openai_capabilities": []string{"videos"},
					"model_mapping": map[string]any{task.Model: task.UpstreamModel},
					"openai_videos": map[string]any{"resolutions": []string{"480p"}, "min_seconds": 5, "max_seconds": 5, "default_seconds": 5,
						"reference_format": format, "reference_limits": map[string]any{"max_images": 1, "max_total": 1, "reference_resolutions": []string{"480p"}}}}
				require.NoError(t, service.NormalizeOpenAIVideoRelayCredentials(service.PlatformOpenAI, service.AccountTypeAPIKey, creds))
				return creds
			}
			first, err := accounts.GetByID(ctx, task.AccountID)
			require.NoError(t, err)
			first.Priority = 1
			first.Credentials = credentials("format-first-fixture", tc.first)
			require.NoError(t, accounts.Update(ctx, first))
			alternate := mustCreateAccount(t, client, &service.Account{Name: "format-alternate-" + task.TaskID, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Priority: 2, Credentials: credentials("format-alt-fixture", tc.selected)})
			require.NoError(t, accounts.BindGroups(ctx, alternate.ID, []int64{task.GroupID}))
			repo := NewVideoRelayRepository(integrationDB)
			queue := repo.(service.VideoRelayQueueRepository)
			// The first queue already has one pending order for this user and an
			// older unresolved marker. The marker keeps its head from being claimed
			// while the second credential's accepted order is dispatched.
			task.SiteFingerprint = fixtureVideoRelayFingerprint(provider.URL + "/v1/videos")
			task.CredentialFingerprint = fixtureVideoRelayFingerprint("format-first-fixture")
			task.RouteFingerprint = fixtureVideoRelayFingerprint(task.SiteFingerprint, task.CredentialFingerprint)
			prior := task
			prior.TaskID = videoRelayFixtureID()
			require.NoError(t, repo.Reserve(ctx, &prior))
			marked, err := repo.AcquireSend(ctx, &prior)
			require.NoError(t, err)
			pending := task
			pending.TaskID = videoRelayFixtureID()
			pending = queuedFixture(t, repo, pending, 0)
			requireInlineColumns(t, integrationDB, pending.TaskID, true, 0)
			probe := &videoRelayFormatReserveProbe{VideoRelayRepository: repo, VideoRelayQueueRepository: queue}
			h := newVideoRelayAuditRouter(t, integrationDB, probe)
			key, err := NewAPIKeyRepository(client, integrationDB).GetByID(ctx, task.APIKeyID)
			require.NoError(t, err)
			response := videoRelayAuditRequest(h, key.Key, http.MethodPost, "/v1/videos", `{"model":"video-public","prompt":"use single image","seconds":5,"resolution":"480p","images":["`+link+`"]}`)
			acceptedID := inlineAcceptedID(t, response)
			require.Len(t, probe.attempts, 2)
			require.Equal(t, first.ID, probe.attempts[0].accountID)
			require.ErrorIs(t, probe.attempts[0].err, service.ErrVideoRelayQueueUnavailable)
			require.Equal(t, alternate.ID, probe.attempts[1].accountID)
			require.NoError(t, probe.attempts[1].err)
			require.Equal(t, acceptedID, probe.attempts[1].id)
			_, err = repo.Get(ctx, probe.attempts[0].id, task.UserID, task.APIKeyID)
			require.ErrorIs(t, err, service.ErrVideoRelayNotFound, "first queue rejection was known to have written nothing")
			var orders int
			require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM video_relay_tasks WHERE user_id=$1`, task.UserID).Scan(&orders))
			require.Equal(t, 3, orders, "two pre-existing fixtures and one real acceptance")
			accepted, err := repo.Get(ctx, acceptedID, task.UserID, task.APIKeyID)
			require.NoError(t, err)
			require.Equal(t, alternate.ID, accepted.AccountID)
			require.NotEqual(t, task.CredentialFingerprint, accepted.CredentialFingerprint)
			require.Equal(t, fixtureVideoRelayFingerprint("format-alt-fixture"), accepted.CredentialFingerprint)
			assertVideoRelayFunds(t, integrationDB, *accepted, 9.5, 0.5, 0)
			require.Zero(t, posts.Load())

			// The array choice retains the real old small manifest; the frame
			// choice writes the new manifest with its explicit accepted format.
			checkManifest := func(raw []byte, format string) {
				t.Helper()
				var decoded map[string]json.RawMessage
				require.NoError(t, json.Unmarshal(raw, &decoded))
				if format == service.VideoRelayReferenceArrays {
					require.NotContains(t, decoded, "format")
					require.JSONEq(t, `["`+link+`"]`, string(decoded["images"]))
					require.JSONEq(t, `"use single image"`, string(decoded["prompt"]))
					return
				}
				require.JSONEq(t, `2`, string(decoded["format"]))
				require.JSONEq(t, `"`+format+`"`, string(decoded["reference_format"]))
				require.NotContains(t, decoded, "prompt")
				var data map[string]json.RawMessage
				require.NoError(t, json.Unmarshal(decoded["request"], &data))
				require.JSONEq(t, `[{"url":"`+link+`"}]`, string(data["images"]))
				require.JSONEq(t, `"use single image"`, string(data["prompt"]))
			}
			checkManifest(probe.attempts[0].manifest, tc.first)
			var persisted []byte
			var noInline bool
			require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT queued_payload,queued_inline_payload IS NULL FROM video_relay_tasks WHERE task_id=$1`, acceptedID).Scan(&persisted, &noInline))
			require.True(t, noInline)
			require.Equal(t, probe.attempts[1].manifest, persisted)
			checkManifest(persisted, tc.selected)

			// The second credential's actual fresh sender claims these persisted
			// bytes, not the earlier attempted format or foreground input.
			freshDB := videoRelayIndependentDB(t)
			fresh := newVideoRelayAuditRouter(t, freshDB, NewVideoRelayRepository(freshDB))
			fresh.sendAccepted(t, response)
			require.EqualValues(t, 1, posts.Load())
			require.Len(t, seen, 1)
			submitted := <-seen
			require.Equal(t, "Bearer format-alt-fixture", submitted.authorization)
			require.JSONEq(t, `"`+task.UpstreamModel+`"`, string(submitted.body["model"]))
			require.JSONEq(t, `"use single image"`, string(submitted.body["prompt"]))
			for _, field := range []string{"image", "last_frame", "videos", "audios"} {
				require.NotContains(t, submitted.body, field)
			}
			if tc.selected == service.VideoRelayReferenceArrays {
				require.JSONEq(t, `["`+link+`"]`, string(submitted.body["images"]))
				require.NotContains(t, submitted.body, "reference_images")
			} else {
				require.JSONEq(t, `["`+link+`"]`, string(submitted.body["reference_images"]))
				require.NotContains(t, submitted.body, "images")
			}
			requireInlineColumns(t, freshDB, acceptedID, false, 0)
			assertVideoRelayFunds(t, freshDB, *accepted, 9.5, 0, 1)
			requireInlineColumns(t, freshDB, pending.TaskID, true, 0)
			expireFixtureQueue(t, repo, integrationDB, task.SiteFingerprint)
			_, _, err = repo.Settle(ctx, marked, service.VideoRelaySettlement{FailureReason: service.VideoRelayNotSent})
			require.NoError(t, err)
			require.EqualValues(t, 1, posts.Load())
		})
	}
}

func TestVideoRelayContinuationRevokedBeforeSendRefundsWithoutPost(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, 0)
	var posts atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		http.Error(w, "unexpected post", http.StatusBadRequest)
	}))
	t.Cleanup(provider.Close)
	setupVideoRelayAuditRoute(t, task, provider.URL, "continuation-fixture")
	client := testEntClient(t)
	accounts := NewAccountRepository(client, integrationDB, nil)
	account, err := accounts.GetByID(ctx, task.AccountID)
	require.NoError(t, err)
	settings := account.Credentials[service.OpenAIVideoRelayCredentialsKey].(map[string]any)
	settings["reference_format"] = "arrays"
	settings["reference_limits"] = map[string]any{"max_total": 1, "allow_previous_video": true, "reference_resolutions": []string{"480p"}}
	require.NoError(t, service.NormalizeOpenAIVideoRelayCredentials(account.Platform, account.Type, account.Credentials))
	require.NoError(t, accounts.Update(ctx, account))
	key, err := NewAPIKeyRepository(client, integrationDB).GetByID(ctx, task.APIKeyID)
	require.NoError(t, err)
	repo := NewVideoRelayRepository(integrationDB)
	h := newVideoRelayAuditRouter(t, integrationDB, repo)
	res := videoRelayAuditRequest(h, key.Key, http.MethodPost, "/v1/videos", `{"model":"video-public","prompt":"continue","seconds":5,"resolution":"480p","previous_video":{"video_url":"https://example.invalid/previous.mp4"}}`)
	task.TaskID = inlineAcceptedID(t, res)
	accepted, err := repo.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
	require.NoError(t, err)
	require.Equal(t, service.VideoRelayHeld, accepted.BillingState)
	require.Positive(t, accepted.HoldAmount)
	require.Zero(t, posts.Load())
	account, err = accounts.GetByID(ctx, task.AccountID)
	require.NoError(t, err)
	account.Credentials[service.OpenAIVideoRelayCredentialsKey].(map[string]any)["reference_limits"] = map[string]any{}
	require.NoError(t, service.NormalizeOpenAIVideoRelayCredentials(account.Platform, account.Type, account.Credentials))
	require.NoError(t, accounts.Update(ctx, account))
	h = newVideoRelayAuditRouter(t, integrationDB, repo)
	h.sendAccepted(t, res)
	stored, err := repo.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
	require.NoError(t, err)
	require.Equal(t, service.VideoRelayRefunded, stored.BillingState)
	require.Zero(t, posts.Load())
	assertVideoRelayFunds(t, integrationDB, *stored, 10, 0, 0)
}
