//go:build unit && !red_old

package handler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/imagetaskref"
	"github.com/Wei-Shaw/sub2api/internal/securityaudit"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type imageTaskReferenceUpstream struct {
	service.HTTPUpstream
	send func(*http.Request) (*http.Response, error)
}

func (u imageTaskReferenceUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	return u.send(req)
}

func TestImageTaskAuditOverloadPreservesPolicyBlock(t *testing.T) {
	ctx, release := httputil.WithRequestBodyMemoryBudget(context.Background(), httputil.NewBodyMemoryBudget(1))
	defer release()
	ctx, memory := httputil.WithImageRequestAuditMemory(ctx)
	_, err := httputil.ReserveImageRequestAuditMemory(ctx, []byte(`{"prompt":"draw a leaf"}`))
	require.ErrorIs(t, err, httputil.ErrRequestBodyMemoryBudget)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	blocked := &securityaudit.Decision{Kind: securityaudit.DecisionBlock}
	require.False(t, rejectImageTaskAuditOverload(c, memory, blocked))
	require.False(t, c.Writer.Written(), "the caller can still write the existing policy rejection")
	require.True(t, rejectImageTaskAuditOverload(c, memory, nil))
	require.Equal(t, http.StatusServiceUnavailable, w.Code)
	require.Equal(t, "image_source_unavailable", gjson.Get(w.Body.String(), "error.code").String())
}

func TestAsyncImageReferenceUsesOriginalAndKeepsIndependentTasks(t *testing.T) {
	for _, platform := range []string{service.PlatformOpenAI, service.PlatformGrok} {
		t.Run(platform, func(t *testing.T) {
			h, store, _, _ := newLocalAsyncFixture(t, 1<<20)
			original, changed, mask := localAsyncPNG(t, 8), localAsyncPNG(t, 9), localAsyncPNG(t, 10)
			type dispatch struct {
				body        []byte
				contentType string
				resume      chan struct{}
			}
			dispatched := make(chan dispatch, 4)
			stop := make(chan struct{})
			defer close(stop)
			send := func(req *http.Request) (*http.Response, error) {
				body, err := io.ReadAll(req.Body)
				if err != nil {
					return nil, err
				}
				resume := make(chan struct{})
				dispatched <- dispatch{body, req.Header.Get("Content-Type"), resume}
				select {
				case <-resume:
				case <-stop:
					return nil, context.Canceled
				case <-req.Context().Done():
					return nil, req.Context().Err()
				}
				output := original
				if strings.HasSuffix(req.URL.Path, "/edits") {
					output = changed
				}
				response := fmt.Sprintf(`{"data":[{"b64_json":%q}]}`, base64.StdEncoding.EncodeToString(output))
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
					Body: io.NopCloser(strings.NewReader(response))}, nil
			}
			model, groupID := "gpt-image-2", int64(24)
			if platform == service.PlatformGrok {
				enableGrokMediaValidationTestScheduler(t)
				gateway, _, _, upstream := newGrokMediaSlotHandler(t, false, false)
				upstream.call = func(req *http.Request, _ int64) (*http.Response, error) { return send(req) }
				h.openAI = gateway
				model = "grok-imagine-image-2.0"
			} else {
				account := newOpenAIImagesSizeRoutingAccount(17, "1K")
				account.GroupIDs = []int64{groupID}
				account.Type = service.AccountTypeAPIKey
				account.Credentials = map[string]any{"base_url": "https://fixture.invalid/v1", "api_key": "synthetic"}
				h.openAI = newOpenAIImagesSizeRoutingTestHandler(t, []service.Account{account}, imageTaskReferenceUpstream{send: send})
			}
			h.execute = h.executeWithGateway
			budget := httputil.NewBodyMemoryBudget(2 << 20)
			router := gin.New()
			router.Use(middleware2.RequestBodyLimit(1<<20, budget), func(c *gin.Context) {
				keyID := int64(9)
				if c.GetHeader("X-Fixture-Other-Key") == "1" {
					keyID = 10
				}
				c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 7})
				c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{ID: keyID, UserID: 7,
					User: &service.User{ID: 7, Status: service.StatusActive, Balance: 10}, GroupID: &groupID,
					Group: &service.Group{ID: groupID, Platform: platform, Status: service.StatusActive, AllowImageGeneration: true}})
				c.Request = c.Request.WithContext(httputil.WithDecodedRequestBodyLimit(c.Request.Context(), 1<<20))
				c.Next()
			})
			router.POST("/v1/images/generations/async", h.Submit)
			router.POST("/v1/images/edits/async", h.Submit)
			router.GET("/v1/images/tasks/:task_id", h.Get)
			poll := func(id string) {
				t.Helper()
				require.Eventually(t, func() bool {
					w := httptest.NewRecorder()
					router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/images/tasks/"+id, nil))
					return w.Code == http.StatusOK && gjson.Get(w.Body.String(), "status").String() == "completed" &&
						gjson.Get(w.Body.String(), "reference_expires_at").Int() > time.Now().Unix()
				}, time.Second, 5*time.Millisecond)
			}
			pop := func() dispatch {
				t.Helper()
				select {
				case call := <-dispatched:
					return call
				case <-time.After(time.Second):
					t.Fatal("accepted task did not dispatch")
					return dispatch{}
				}
			}
			initial := httptest.NewRecorder()
			generate := httptest.NewRequest(http.MethodPost, "/v1/images/generations/async", strings.NewReader(fmt.Sprintf(`{"model":%q,"prompt":"fixture"}`, model)))
			generate.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(initial, generate)
			require.Equal(t, http.StatusAccepted, initial.Code, initial.Body.String())
			firstID := gjson.Get(initial.Body.String(), "task_id").String()
			close(pop().resume)
			poll(firstID)

			edit := func(source string, digest [32]byte, otherKey bool, model, prompt, stream string) *httptest.ResponseRecorder {
				t.Helper()
				var wire bytes.Buffer
				writer := multipart.NewWriter(&wire)
				if model != "" {
					require.NoError(t, writer.WriteField("model", model))
				}
				if stream != "" {
					require.NoError(t, writer.WriteField("stream", stream))
				}
				require.NoError(t, writer.WriteField("prompt", prompt))
				header := make(textproto.MIMEHeader)
				header.Set("Content-Disposition", `form-data; name="image[]"`)
				header.Set("Content-Type", imagetaskref.JSON)
				part, err := writer.CreatePart(header)
				require.NoError(t, err)
				_, err = fmt.Fprintf(part, `{"task_id":%q,"index":0,"sha256":"%x"}`, source, digest)
				require.NoError(t, err)
				for _, field := range []struct {
					name string
					data []byte
				}{{"image[]", changed}, {"mask", mask}} {
					part, err := writer.CreateFormFile(field.name, "fixture.png")
					require.NoError(t, err)
					_, err = part.Write(field.data)
					require.NoError(t, err)
				}
				require.NoError(t, writer.Close())
				req := httptest.NewRequest(http.MethodPost, "/v1/images/edits/async", &wire)
				req.Header.Set("Content-Type", imagetaskref.Multipart+"; boundary="+writer.Boundary())
				if otherKey {
					req.Header.Set("X-Fixture-Other-Key", "1")
				}
				w := httptest.NewRecorder()
				router.ServeHTTP(w, req)
				return w
			}
			const prompt = "edit background"
			const missingSource = "imgtask_00000000000000000000000000000000"
			var invalid *httptest.ResponseRecorder
			if platform == service.PlatformOpenAI {
				invalid = edit(missingSource, sha256.Sum256(original), false, model, prompt, "true")
				require.Contains(t, invalid.Body.String(), "streaming")
			} else {
				invalid = edit(missingSource, sha256.Sum256(original), false, "", prompt, "")
				require.Contains(t, invalid.Body.String(), "model is required")
			}
			require.Equal(t, http.StatusBadRequest, invalid.Code, invalid.Body.String())
			denied := edit(firstID, sha256.Sum256(original), true, model, prompt, "")
			require.Equal(t, http.StatusNotFound, denied.Code, denied.Body.String())
			require.Equal(t, "image_source_not_found", gjson.Get(denied.Body.String(), "error.code").String())
			mismatch := edit(firstID, sha256.Sum256(changed), false, model, prompt, "")
			require.Equal(t, http.StatusConflict, mismatch.Code, mismatch.Body.String())
			require.Equal(t, firstID, gjson.Get(mismatch.Body.String(), "error.source.task_id").String())
			require.Equal(t, "image_source_digest_mismatch", gjson.Get(mismatch.Body.String(), "error.code").String())
			busyCtx, releaseBusy := httputil.WithRequestBodyMemoryBudget(context.Background(), budget)
			defer releaseBusy()
			require.NoError(t, httputil.ReserveRequestBodyMemory(busyCtx, (2<<20)-(60<<10)))
			busy := edit(firstID, sha256.Sum256(original), false, model, prompt, "")
			require.Equal(t, http.StatusServiceUnavailable, busy.Code, busy.Body.String())
			require.Equal(t, "image_source_unavailable", gjson.Get(busy.Body.String(), "error.code").String())
			require.Equal(t, "1", busy.Header().Get("Retry-After"))
			releaseBusy()
			escapedPrompt := strings.Repeat("<", 80<<10)
			busy = edit(firstID, sha256.Sum256(original), false, model, escapedPrompt, "")
			require.Equal(t, http.StatusServiceUnavailable, busy.Code, busy.Body.String())
			require.Equal(t, "image_source_unavailable", gjson.Get(busy.Body.String(), "error.code").String())
			require.Zero(t, budget.Snapshot().Used)
			require.Empty(t, dispatched)
			store.mu.RLock()
			taskCount := len(store.tasks)
			store.mu.RUnlock()
			require.Equal(t, 1, taskCount)

			sourceID := firstID
			for _, previous := range [][]byte{original, changed} {
				accepted := edit(sourceID, sha256.Sum256(previous), false, model, prompt, "")
				require.Equal(t, http.StatusAccepted, accepted.Code, accepted.Body.String())
				id := gjson.Get(accepted.Body.String(), "task_id").String()
				require.NotEqual(t, sourceID, id)
				call := pop()
				require.GreaterOrEqual(t, budget.Snapshot().Used, int64(len(previous)+len(changed)+len(mask)),
					"the task must retain its restored body while the upstream is blocked")
				if platform == service.PlatformGrok {
					require.Contains(t, call.contentType, "application/json")
					require.Equal(t, prompt, gjson.GetBytes(call.body, "prompt").String())
					for field, data := range map[string][]byte{"images.0.url": previous, "images.1.url": changed, "mask.url": mask} {
						require.Equal(t, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(data), gjson.GetBytes(call.body, field).String(), field)
					}
					close(call.resume)
					poll(id)
					sourceID = id
					continue
				}
				kind, params, err := mime.ParseMediaType(call.contentType)
				require.NoError(t, err)
				require.Equal(t, "multipart/form-data", kind)
				reader := multipart.NewReader(bytes.NewReader(call.body), params["boundary"])
				for _, want := range []struct {
					field string
					data  []byte
				}{
					{"model", []byte(model)}, {"prompt", []byte("edit background")}, {"image[]", previous}, {"image[]", changed}, {"mask", mask},
				} {
					part, err := reader.NextPart()
					require.NoError(t, err)
					data, err := io.ReadAll(part)
					require.NoError(t, err)
					require.Equal(t, want.field, part.FormName())
					require.Equal(t, want.data, data)
				}
				close(call.resume)
				poll(id)
				sourceID = id
			}
			first, err := h.tasks.Get(context.Background(), service.ImageTaskOwner{UserID: 7, APIKeyID: 9}, firstID)
			require.NoError(t, err)
			require.Equal(t, service.ImageTaskStatusCompleted, first.Status)
			require.Eventually(t, func() bool { return budget.Snapshot().Used == 0 }, time.Second, 5*time.Millisecond)
		})
	}
}
