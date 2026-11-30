//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type videoRelayUserReadFixture struct {
	*videoRelaySubmissionStore
	ownerReads int
}

func (r *videoRelayUserReadFixture) GetByUser(_ context.Context, id string, userID int64) (*VideoRelayTask, error) {
	r.ownerReads++
	if r.task.TaskID != id || r.task.UserID != userID {
		return nil, ErrVideoRelayNotFound
	}
	task := r.task
	return &task, nil
}
func (r *videoRelayUserReadFixture) ListVideoRelay(context.Context, VideoRelayListFilter) (VideoRelayListPage, error) {
	panic("download must not list tasks")
}

func TestVideoRelayWebDownloadUsesSafeStatusAndOriginalScope(t *testing.T) {
	received := make(chan http.Header, 2)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received <- r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"code":"account_disabled","message":"provider fixture unavailable"}}`)
	}))
	t.Cleanup(provider.Close)
	cfg := &config.Config{}
	cfg.Security.URLAllowlist.AllowPrivateHosts = true
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	account := &Account{ID: 21, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{
		"base_url": provider.URL, "api_key": "fixture-provider",
		credKeyHeaderOverrideEnabled: true,
		credKeyHeaderOverrides:       map[string]any{"x-fixture-user": "{{user_id}}", "x-fixture-key": "{{api_key_id}}", "x-fixture-group": "{{group_id}}"},
	}}
	accounts := &videoRelayIdentityAccounts{account: account}
	gateway := &OpenAIGatewayService{cfg: cfg, accountRepo: accounts, httpUpstream: videoRelayTestTransport{client: provider.Client()}}
	route, err := gateway.videoRelayRoute(account)
	require.NoError(t, err)
	store := &videoRelayUserReadFixture{videoRelaySubmissionStore: &videoRelaySubmissionStore{task: VideoRelayTask{
		TaskID: "video_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", UserID: 7, APIKeyID: 31, GroupID: 42, AccountID: account.ID,
		UpstreamTaskID: "fixture-completed", Status: VideoRelayStatusCompleted, BillingState: VideoRelayCharged,
		SiteFingerprint: route.site, CredentialFingerprint: route.credential, RouteFingerprint: route.fingerprint,
	}}}
	svc := NewVideoRelayService(store, gateway, nil)
	rules := &ErrorPassthroughService{}
	status := http.StatusUnauthorized
	rules.setLocalCache([]*model.ErrorPassthroughRule{{Enabled: true, Platforms: []string{PlatformOpenAI}, ErrorCodes: []int{401}, MatchMode: model.MatchModeAny, ResponseCode: &status}})
	ctx := WithHeaderOverrideRequestScope(context.Background(), 7, 31, &store.task.GroupID)
	type markerKey struct{}
	for _, web := range []bool{false, true} {
		gateway.ClearAccountSchedulingBlock(account.ID)
		require.False(t, gateway.isOpenAIAccountRuntimeBlocked(account))
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequestWithContext(context.WithValue(ctx, markerKey{}, "original-request"), http.MethodGet, "/fixture/content", nil)
		if web {
			c.Request = c.Request.WithContext(context.WithValue(context.Background(), markerKey{}, "original-request"))
		}
		BindErrorPassthroughService(c, rules)
		var download *VideoRelayDownload
		var failure *VideoRelayError
		if web {
			download, failure = svc.DownloadByUser(c, 7, store.task.TaskID, nil)
			require.Equal(t, http.StatusBadGateway, failure.Status)
			require.Zero(t, failure.UpstreamStatus)
		} else {
			download, failure = svc.Download(c, &APIKey{UserID: 7, ID: 31}, store.task.TaskID, nil)
			require.Equal(t, http.StatusUnauthorized, failure.Status, "the original API still follows its configured error rule")
		}
		require.Nil(t, download)
		require.NotNil(t, failure)
		require.Equal(t, videoRelayDownloadMessage, failure.Message)
		require.Equal(t, "original-request", c.Request.Context().Value(markerKey{}), "web must preserve the existing request context values")
		headers := <-received
		require.Equal(t, "7", headers.Get("x-fixture-user"))
		require.Equal(t, "31", headers.Get("x-fixture-key"))
		require.Equal(t, "42", headers.Get("x-fixture-group"))
		require.Equal(t, "Bearer fixture-provider", headers.Get("Authorization"))
		events, ok := c.Get(OpsUpstreamErrorsKey)
		require.True(t, ok)
		require.Len(t, events, 1)
		require.Equal(t, "7", events.([]*OpsUpstreamErrorEvent)[0].ReportedHeaders["x-fixture-user"])
		require.True(t, gateway.isOpenAIAccountRuntimeBlocked(account), "the original account health handling still runs")
	}
	require.Equal(t, 1, store.ownerReads)
	require.Equal(t, 1, store.reads)
	require.Equal(t, 2, accounts.reads)
	require.Equal(t, VideoRelayCharged, store.task.BillingState)
}
