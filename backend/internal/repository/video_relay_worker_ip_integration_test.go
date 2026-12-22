//go:build integration && !red_old

package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestSupervisedVideoRelayQueueRechecksPeerIPPolicyInAuthorizationRead(t *testing.T) {
	t.Setenv("SUB2API_WORKER", "1")
	ctx := context.Background()
	settingRepo := NewSettingRepository(testEntClient(t))
	keys := []string{service.SettingKeyAPIKeyACLTrustForwardedIP, service.SettingKeyForwardedClientIPHeaders}
	old, err := settingRepo.GetMultiple(ctx, keys)
	require.NoError(t, err)
	t.Cleanup(func() {
		for _, key := range keys {
			if value, ok := old[key]; ok {
				require.NoError(t, settingRepo.Set(ctx, key, value))
			} else {
				require.NoError(t, settingRepo.Delete(ctx, key))
			}
		}
	})
	for _, scenario := range []struct{ acl, malformed bool }{{true, false}, {false, false}, {true, true}} {
		t.Run(fmt.Sprintf("acl=%v/malformed=%v", scenario.acl, scenario.malformed), func(t *testing.T) {
			acl := scenario.acl
			initial := map[string]string{keys[0]: "false", keys[1]: `["X-Original-IP"]`}
			if scenario.malformed {
				initial[keys[0]], initial[keys[1]] = "true", "{invalid"
			}
			require.NoError(t, settingRepo.SetMultiple(ctx, initial))
			task := newVideoRelayTask(t, 10, 0.5)
			var posts atomic.Int32
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				posts.Add(1)
				_, _ = io.WriteString(w, `{"id":"worker-ip-fixture","status":"queued"}`)
			}))
			defer provider.Close()
			setupVideoRelayAuditRoute(t, task, provider.URL, "worker-queue-ip-policy")
			if acl {
				_, err := integrationDB.ExecContext(ctx, `UPDATE api_keys SET ip_whitelist='["192.0.2.1"]'::jsonb WHERE id=$1`, task.APIKeyID)
				require.NoError(t, err)
			}
			key, err := NewAPIKeyRepository(testEntClient(t), integrationDB).GetByID(ctx, task.APIKeyID)
			require.NoError(t, err)
			underlying := NewVideoRelayRepository(integrationDB)
			router := newVideoRelayAuditRouter(t, integrationDB, underlying)
			router.cfg.SetForwardedClientIPSettings(false, []string{"X-Original-IP"})
			settings := service.NewSettingService(settingRepo, router.cfg)
			endpoint := gin.New()
			require.NoError(t, endpoint.SetTrustedProxies(nil))
			endpoint.Use(middleware.SessionBindingContext(router.cfg, settings))
			endpoint.POST("/v1/videos", router.auth, router.submit)
			accepted := videoRelayAuditRequest(endpoint, key.Key, http.MethodPost, "/v1/videos", videoRelayQueueFixtureBody)
			require.Equal(t, http.StatusOK, accepted.Code, accepted.Body.String())
			// A peer commits a different trust policy while the sending worker still
			// holds its original config. The final locked source read must see it.
			if !scenario.malformed {
				require.NoError(t, settingRepo.SetMultiple(ctx, map[string]string{keys[0]: "true", keys[1]: `["X-Peer-IP"]`}))
			}
			require.False(t, router.cfg.ForwardedClientIPSettings().TrustForwardedIP)
			router.sendAccepted(t, accepted)
			var response struct{ ID string }
			require.NoError(t, json.Unmarshal(accepted.Body.Bytes(), &response))
			task.TaskID = response.ID
			stored, err := underlying.Get(ctx, response.ID, task.UserID, task.APIKeyID)
			require.NoError(t, err)
			if acl && !scenario.malformed {
				require.Nil(t, stored.SentAt)
				require.Equal(t, service.VideoRelayRefunded, stored.BillingState)
				require.Zero(t, posts.Load())
				assertVideoRelayFunds(t, integrationDB, task, 10, 0, 0)
			} else {
				require.NotNil(t, stored.SentAt)
				require.EqualValues(t, 1, posts.Load())
				assertVideoRelayFunds(t, integrationDB, task, 9.5, 0.5, 0)
			}
		})
	}
}

type workerIPGrantInterleave struct {
	service.VideoRelayRepository
	service.VideoRelayQueueRepository
	change    func()
	firstErr  error
	attempted int
}

func (r *workerIPGrantInterleave) AcquireQueueSend(ctx context.Context, claim *service.VideoRelayTask, authorize func(*service.VideoRelayQueueSources) error) (*service.VideoRelayTask, error) {
	r.attempted++
	result, err := r.VideoRelayQueueRepository.AcquireQueueSend(ctx, claim, func(sources *service.VideoRelayQueueSources) error {
		if err := authorize(sources); err != nil {
			return err
		}
		if r.attempted == 1 {
			r.change()
		}
		return nil
	})
	if r.attempted == 1 {
		r.firstErr = err
	}
	return result, err
}

func TestSupervisedVideoRelayQueueRejectsPeerPolicyChangeAfterAuthorization(t *testing.T) {
	t.Setenv("SUB2API_WORKER", "1")
	ctx := context.Background()
	settingRepo := NewSettingRepository(testEntClient(t))
	keys := []string{service.SettingKeyAPIKeyACLTrustForwardedIP, service.SettingKeyForwardedClientIPHeaders}
	old, err := settingRepo.GetMultiple(ctx, keys)
	require.NoError(t, err)
	t.Cleanup(func() {
		for _, k := range keys {
			if value, ok := old[k]; ok {
				require.NoError(t, settingRepo.Set(ctx, k, value))
			} else {
				require.NoError(t, settingRepo.Delete(ctx, k))
			}
		}
	})
	require.NoError(t, settingRepo.SetMultiple(ctx, map[string]string{keys[0]: "true", keys[1]: `["X-Original-IP"]`}))
	task := newVideoRelayTask(t, 10, 0.5)
	var posts atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		_, _ = io.WriteString(w, `{"id":"peer-grant-race","status":"queued"}`)
	}))
	defer provider.Close()
	setupVideoRelayAuditRoute(t, task, provider.URL, "worker-queue-grant-race")
	_, err = integrationDB.ExecContext(ctx, `UPDATE api_keys SET ip_whitelist='["192.0.2.1"]'::jsonb WHERE id=$1`, task.APIKeyID)
	require.NoError(t, err)
	key, err := NewAPIKeyRepository(testEntClient(t), integrationDB).GetByID(ctx, task.APIKeyID)
	require.NoError(t, err)
	underlying := NewVideoRelayRepository(integrationDB)
	peerDB := videoRelayIndependentDB(t)
	probe := &workerIPGrantInterleave{VideoRelayRepository: underlying, VideoRelayQueueRepository: underlying.(service.VideoRelayQueueRepository)}
	probe.change = func() {
		_, err := peerDB.ExecContext(ctx, `UPDATE settings SET value='false' WHERE key=$1`, keys[0])
		require.NoError(t, err)
		require.Zero(t, posts.Load())
	}
	router := newVideoRelayAuditRouter(t, integrationDB, probe)
	router.cfg.SetForwardedClientIPSettings(true, []string{"X-Original-IP"})
	settings := service.NewSettingService(settingRepo, router.cfg)
	endpoint := gin.New()
	require.NoError(t, endpoint.SetTrustedProxies(nil))
	endpoint.Use(middleware.SessionBindingContext(router.cfg, settings))
	endpoint.POST("/v1/videos", router.auth, router.submit)
	accepted := videoRelayAuditRequest(endpoint, key.Key, http.MethodPost, "/v1/videos", videoRelayQueueFixtureBody)
	require.Equal(t, http.StatusOK, accepted.Code, accepted.Body.String())
	router.sendAccepted(t, accepted)
	require.ErrorIs(t, probe.firstErr, service.ErrVideoRelayQueueSourceChanged)
	require.GreaterOrEqual(t, probe.attempted, 2)
	var response struct{ ID string }
	require.NoError(t, json.Unmarshal(accepted.Body.Bytes(), &response))
	task.TaskID = response.ID
	stored, err := underlying.Get(ctx, response.ID, task.UserID, task.APIKeyID)
	require.NoError(t, err)
	require.Nil(t, stored.SentAt)
	require.Equal(t, service.VideoRelayRefunded, stored.BillingState)
	require.Zero(t, posts.Load())
	assertVideoRelayFunds(t, integrationDB, task, 10, 0, 0)
}
