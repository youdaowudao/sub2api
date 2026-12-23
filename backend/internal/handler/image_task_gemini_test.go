//go:build unit && !red_old

package handler

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/imagetaskref"
	"github.com/Wei-Shaw/sub2api/internal/securityaudit"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestGeminiImageTaskSubmissionRejectsInvalidRequestBeforeCreatingTask(t *testing.T) {
	for _, tc := range []struct {
		name, target, body, query string
		status                    int
	}{
		{name: "other platform", target: service.PlatformOpenAI, status: http.StatusNotFound},
		{name: "not an image request", target: service.PlatformGemini, body: `{}`, status: http.StatusBadRequest},
		{name: "streaming request", target: service.PlatformGemini, body: `{"stream":true}`, status: http.StatusBadRequest},
		{name: "streaming alt", target: service.PlatformGemini, query: "?alt=sse", body: `{"generationConfig":{"responseModalities":["IMAGE"]}}`, status: http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &asyncImageMemoryStore{tasks: make(map[string]*service.ImageTaskRecord)}
			h := NewAsyncImageHandler(service.NewImageTaskServiceWithUploader(store, nil, time.Hour, time.Minute), nil)
			gateway := &GatewayHandler{}
			router := gin.New()
			router.POST("/v1beta/models/*modelAction", func(c *gin.Context) {
				c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{ID: 9, UserID: 7, Group: &service.Group{ID: 3, Platform: service.PlatformComposite, AllowImageGeneration: true}})
				c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 7})
				c.Request = c.Request.WithContext(service.WithResolvedTargetPlatform(c.Request.Context(), tc.target))
				h.SubmitGemini(c, gateway, "https://api.example.invalid")
			})
			req := httptest.NewRequest(http.MethodPost, "/v1beta/models/nano-banana-3:generateContent/async"+tc.query, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			require.Equal(t, tc.status, w.Code, w.Body.String())
			require.Empty(t, store.tasks)
		})
	}
}

func TestGeminiImageTaskLocalSVGIsAnAttachment(t *testing.T) {
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	c.Request.Header.Set("Range", "bytes=0-1")
	writeLocalImageDownload(c, &service.LocalImageDownload{
		Reader: io.NopCloser(bytes.NewReader(svg)), ContentType: service.ImageSVGContentType,
		SizeBytes: int64(len(svg)), ExpiresAt: time.Now().Add(time.Hour).Unix(),
	})
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, svg, w.Body.Bytes())
	require.Equal(t, `attachment; filename="image.svg"`, w.Header().Get("Content-Disposition"))
	require.Contains(t, w.Header().Get("Content-Security-Policy"), "sandbox")
	require.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"))
	require.NotEmpty(t, w.Header().Get("Content-Length"))
	require.Empty(t, w.Header().Get("Content-Range"))
}

func TestGeminiImageTaskGatewayDisconnectFailoverAndUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, failureStatus := range []int{0, http.StatusTooManyRequests, http.StatusGatewayTimeout} {
		failUpstream := failureStatus != 0
		name := fmt.Sprintf("fail_first_dispatch=%t", failUpstream)
		if failureStatus == http.StatusGatewayTimeout {
			name = "failure_status=504"
		}
		t.Run(name, func(t *testing.T) {
			h, store, _, _ := newLocalAsyncFixture(t, 1<<20)
			if failUpstream {
				setupOpsErrorLogTestQueue(t, 4)
				h.openAI = &OpenAIGatewayHandler{opsService: service.NewOpsService(&ingressRejectOpsRepo{}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)}
			}
			groupID := int64(3)
			price4K := 0.23
			group := &service.Group{ID: groupID, Platform: service.PlatformComposite, Status: service.StatusActive, Hydrated: true,
				AllowImageGeneration: true, RateMultiplier: 1, ImagePrice4K: &price4K}
			key := &service.APIKey{ID: 9, UserID: 7, Group: group, GroupID: &groupID, User: &service.User{ID: 7, Balance: 100, Concurrency: 8}}
			var accounts []*service.Account
			for id := int64(1); id <= 3; id++ {
				acc := &service.Account{ID: id, Platform: service.PlatformGemini, Type: service.AccountTypeAPIKey, Priority: int(id),
					Status: service.StatusActive, Schedulable: true, Concurrency: 5, GroupIDs: []int64{groupID},
					AccountGroups: []service.AccountGroup{{AccountID: id, GroupID: groupID}}, Credentials: map[string]any{"api_key": "synthetic-upstream-key"}}
				if id == 1 {
					acc.Type = service.AccountTypeOAuth
					acc.Credentials = map[string]any{"project_id": "synthetic-code-assist"}
				}
				accounts = append(accounts, acc)
			}
			cfg := &config.Config{RunMode: config.RunModeSimple}
			cfg.Gateway.UpstreamResponseReadMaxBytes = 1 << 20
			cfg.Gateway.MaxSameAccountRetriesGemini = 2
			started, release := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			t.Cleanup(unblock)
			image := localAsyncPNG(t, 8)
			payload := `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"` + base64.StdEncoding.EncodeToString(image) + `"}}]}}],"usageMetadata":{"promptTokenCount":4,"candidatesTokenCount":3}}`
			upstream := &compositePoolFakeUpstream{respond: func(_ compositePoolUpstreamCall, index int) *http.Response {
				if index == 0 {
					close(started)
					<-release
					if failUpstream {
						return &http.Response{StatusCode: failureStatus, Header: http.Header{"X-Request-Id": []string{"fixture-gemini-provider-id"}}, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"provider refused Authorization: Bearer secret-test-value https://example.invalid/result"}}`))}
					}
				}
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"X-Request-Id": []string{"same-synthetic-upstream-id"}}, Body: io.NopCloser(strings.NewReader(payload))}
			}}
			snapshot := service.NewSchedulerSnapshotService(&fakeSchedulerCache{accounts: accounts}, nil, nil, nil, nil)
			usage := &compositePoolUsageLogRepo{}
			billing := service.NewBillingService(cfg, nil)
			bcs := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
			t.Cleanup(bcs.Stop)
			gatewayService := service.NewGatewayService(nil, &fakeGroupRepo{group: group}, usage, nil, nil, nil, nil, nil, cfg,
				snapshot, nil, billing, nil, bcs, nil, upstream, &service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			audit := &turnCountingEngine{mode: securityaudit.ModeBlocking}
			gateway := &GatewayHandler{gatewayService: gatewayService, billingCacheService: bcs,
				geminiCompatService:      service.NewGeminiMessagesCompatService(&grokCredentialHandlerRepo{}, nil, nil, nil, nil, nil, upstream, nil, cfg),
				concurrencyHelper:        NewConcurrencyHelper(service.NewConcurrencyService(&fakeConcurrencyCache{}), SSEPingFormatNone, 0),
				securityAuditCoordinator: securityaudit.NewCoordinator(nil, audit), maxAccountSwitchesGemini: 2, cfg: cfg}
			budget := pkghttputil.NewBodyMemoryBudget(3 << 20)
			router := gin.New()
			router.Use(middleware2.ClientRequestID(), middleware2.RequestBodyLimit(1<<20, budget))
			router.Use(func(c *gin.Context) {
				c.Set(string(middleware2.ContextKeyAPIKey), key)
				c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: key.UserID, Concurrency: 8})
				ctx := context.WithValue(c.Request.Context(), ctxkey.Group, group)
				ctx = service.WithResolvedTargetPlatform(ctx, service.PlatformGemini)
				ctx = pkghttputil.WithDecodedRequestBodyLimit(ctx, 1<<20)
				c.Request = c.Request.WithContext(ctx)
				c.Next()
			})
			router.POST("/v1beta/models/*modelAction", func(c *gin.Context) { h.SubmitGemini(c, gateway, "https://api.example.invalid") })
			router.GET("/v1/images/tasks/:task_id", h.Get)
			router.GET("/v1/images/tasks/:task_id/content/:index", h.DownloadLocal)

			mask := localAsyncPNG(t, 9)
			submit := func(ctx context.Context, sourceID ...string) string {
				t.Helper()
				body := `{"contents":[{"role":"user","parts":[{"text":"draw a leaf"}]}],"generationConfig":{"responseModalities":["IMAGE"],"imageConfig":{"imageSize":"8K"}}}`
				contentType := "application/json"
				if len(sourceID) > 0 {
					contentType = imagetaskref.JSON
					body = fmt.Sprintf(`{"contents":[{"role":"user","parts":[{"taskImage":{"task_id":%q,"index":0},"imageMetadata":{"referenceType":"BASE_IMAGE"}},{"inlineData":{"mimeType":"image/png","data":%q},"imageMetadata":{"referenceType":"MASK"}},{"text":"edit the leaf"}]}],"generationConfig":{"responseModalities":["IMAGE"],"imageConfig":{"imageSize":"8K"}}}`, sourceID[0], base64.StdEncoding.EncodeToString(mask))
				}
				req := httptest.NewRequest(http.MethodPost, "/v1beta/models/nano-banana-3:generateContent/async", strings.NewReader(body)).WithContext(ctx)
				req.Header.Set("Content-Type", contentType)
				w := httptest.NewRecorder()
				router.ServeHTTP(w, req)
				require.Equal(t, http.StatusAccepted, w.Code, w.Body.String())
				id := gjson.Get(w.Body.String(), "task_id").String()
				require.Regexp(t, `^imgtask_[0-9a-f]{32}$`, id)
				require.Equal(t, id, gjson.Get(w.Body.String(), "id").String())
				require.Equal(t, "/v1/images/tasks/"+id, w.Header().Get("Location"))
				return w.Header().Get("Location")
			}
			poll := func(path string) gjson.Result {
				t.Helper()
				var result gjson.Result
				require.Eventually(t, func() bool {
					w := httptest.NewRecorder()
					router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
					result = gjson.Parse(w.Body.String())
					status := result.Get("status").String()
					return w.Code == http.StatusOK && (status == "completed" || status == "failed")
				}, time.Second, 5*time.Millisecond)
				return result
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			first := submit(ctx)
			cancel()
			select {
			case <-started:
			case <-time.After(time.Second):
				t.Fatal("the detached Gemini task did not reach the upstream")
			}
			if failUpstream {
				unblock()
				task := poll(first)
				require.Equal(t, "failed", task.Get("status").String())
				require.EqualValues(t, failureStatus, task.Get("http_status").Int())
				if failureStatus == http.StatusGatewayTimeout {
					require.Equal(t, "result_unknown", task.Get("error.type").String())
				}
				select {
				case job := <-opsErrorLogQueue:
					require.Equal(t, failureStatus, job.entry.StatusCode)
					require.NotNil(t, job.entry.AccountID)
					require.EqualValues(t, 2, *job.entry.AccountID)
					require.Equal(t, "fixture-gemini-provider-id", job.entry.AsyncTask.ObservedRequestID)
				case <-time.After(time.Second):
					t.Fatal("Gemini task failure not recorded")
				}
				stored, err := store.Get(context.Background(), task.Get("task_id").String())
				require.NoError(t, err)
				require.NotNil(t, stored.AccountID)
				require.EqualValues(t, 2, *stored.AccountID)
				require.Equal(t, "sent", stored.Dispatch)
				require.Contains(t, task.Get("error.message").String(), "provider refused")
				require.NotContains(t, task.Get("error.message").String(), "secret-test-value")
				require.NotContains(t, task.Get("error.message").String(), "https://")
				require.Len(t, upstream.snapshot(), 1)
				require.Empty(t, usage.snapshot())
				require.EqualValues(t, 1, audit.evaluates.Load())
				return
			}

			second := poll(submit(context.Background()))
			require.Equal(t, "failed", second.Get("status").String())
			require.Contains(t, second.Get("error.message").String(), "no image request was sent")
			require.Len(t, upstream.snapshot(), 1)
			unblock()
			completed := poll(first)
			require.Equal(t, "completed", completed.Get("status").String(), completed.Raw)
			require.Eventually(t, func() bool { return budget.Snapshot().Used == 0 }, time.Second, 5*time.Millisecond)
			download := httptest.NewRecorder()
			router.ServeHTTP(download, httptest.NewRequest(http.MethodGet, completed.Get("result.data.0.url").String(), nil))
			require.Equal(t, http.StatusOK, download.Code)
			require.Equal(t, image, download.Body.Bytes())
			require.Greater(t, completed.Get("reference_expires_at").Int(), time.Now().Unix())
			third := poll(submit(context.Background(), completed.Get("task_id").String()))
			require.Equal(t, "completed", third.Get("status").String(), third.Raw)
			require.NotEqual(t, completed.Get("task_id").String(), third.Get("task_id").String())
			calls := upstream.snapshot()
			require.Len(t, calls, 2)
			require.EqualValues(t, 2, calls[0].AccountID, "Code Assist must not consume the native non-streaming task")
			require.Equal(t, "/v1beta/models/nano-banana-3:generateContent", calls[0].Path)
			edit := gjson.ParseBytes(calls[1].Body)
			require.Equal(t, "BASE_IMAGE", edit.Get("contents.0.parts.0.imageMetadata.referenceType").String())
			require.Equal(t, base64.StdEncoding.EncodeToString(image), edit.Get("contents.0.parts.0.inlineData.data").String())
			require.Equal(t, "MASK", edit.Get("contents.0.parts.1.imageMetadata.referenceType").String())
			require.Equal(t, base64.StdEncoding.EncodeToString(mask), edit.Get("contents.0.parts.1.inlineData.data").String())
			require.NotContains(t, string(calls[1].Body), "taskImage")
			logs := usage.snapshot()
			require.Len(t, logs, 2)
			require.NotEqual(t, logs[0].RequestID, logs[1].RequestID)
			for _, log := range logs {
				require.Equal(t, 1, log.ImageCount)
				require.NotNil(t, log.ImageSize)
				require.Equal(t, "8K", *log.ImageSize)
				require.InDelta(t, 0.3402, log.TotalCost, 1e-9, "8K uses the model fallback when only 4K is configured")
			}
			require.EqualValues(t, 3, audit.evaluates.Load(), "one audit for each submitted task")
		})
	}
}
