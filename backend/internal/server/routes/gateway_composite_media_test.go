//go:build !red_old

package routes

import (
	"bytes"
	"context"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type mediaRouteRepoProbe struct {
	compositeRouteRepoStub
	reads int
}

func (r *mediaRouteRepoProbe) ListByGroup(ctx context.Context, id int64, disabled bool) ([]service.CompositeModelRoute, error) {
	r.reads++
	return r.compositeRouteRepoStub.ListByGroup(ctx, id, disabled)
}

func TestCompositeImagesDefaultRoutesPreserveBodyAndSkipResolution(t *testing.T) {
	for _, prefix := range []string{"", "/v1"} {
		for _, endpoint := range []string{"/images/generations", "/images/edits", "/images/generations/async", "/images/edits/async", "/images/batches"} {
			t.Run(prefix+endpoint, func(t *testing.T) {
				group := &service.Group{ID: 8, Platform: service.PlatformComposite}
				repo := &mediaRouteRepoProbe{}
				resolver := service.NewCompositeRouteResolver(repo)
				path := prefix + endpoint
				router := gin.New()
				var (
					wantBody  []byte
					wantModel string
				)
				router.POST(path, compositeTargetPlatformMiddlewareForGroup(resolver, group), func(c *gin.Context) {
					body, err := io.ReadAll(c.Request.Body)
					require.NoError(t, err)
					require.Equal(t, wantBody, body)
					model, _ := service.ResolvedUpstreamModelFromContext(c.Request.Context())
					require.Equal(t, wantModel, model)
					target, _ := service.ResolvedTargetPlatformFromContext(c.Request.Context())
					if wantModel != "" {
						require.Equal(t, service.PlatformOpenAI, target)
					} else {
						require.Empty(t, target)
					}
					c.Status(http.StatusNoContent)
				})

				for _, inputModel := range []string{"", " ", "gpt-image-explicit"} {
					body := []byte(`{"prompt":"fixture"}`)
					contentType := "application/json"
					if inputModel == " " {
						body = []byte(`{"prompt":"fixture","model":""}`)
					} else if inputModel != "" {
						body = []byte(`{"prompt":"fixture","model":"gpt-image-explicit"}`)
					}
					if strings.Contains(endpoint, "/edits") {
						var buffer bytes.Buffer
						writer := multipart.NewWriter(&buffer)
						require.NoError(t, writer.WriteField("prompt", "fixture"))
						if inputModel != "" {
							require.NoError(t, writer.WriteField("model", strings.TrimSpace(inputModel)))
						}
						file, err := writer.CreateFormFile("image", "fixture.png")
						require.NoError(t, err)
						_, err = io.WriteString(file, "fixture image contents")
						require.NoError(t, err)
						require.NoError(t, writer.Close())
						body, contentType = buffer.Bytes(), writer.FormDataContentType()
					}

					wantBody = body
					wantModel = strings.TrimSpace(inputModel)
					if wantModel == "" && endpoint != "/images/batches" {
						wantModel = "gpt-image-2.6-sunburst"
					}
					before := repo.reads
					req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
					req.Header.Set("Content-Type", contentType)
					w := httptest.NewRecorder()
					router.ServeHTTP(w, req)
					require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
					if strings.TrimSpace(inputModel) == "" {
						require.Equal(t, before, repo.reads)
					} else {
						require.Equal(t, before+1, repo.reads)
					}
				}
			})
		}
	}
}

func TestCompositeVideoRelayRoutesUseOpenAIWithoutReadingRouteTable(t *testing.T) {
	repo := &mediaRouteRepoProbe{}
	router := gin.New()
	group := &service.Group{ID: 8, Platform: service.PlatformComposite, ModelPricing: []service.ChannelModelPricing{
		{Platform: service.PlatformOpenAI, BillingMode: service.BillingModeVideo, VideoRules: []service.VideoRelayPriceRule{{}}},
	}}
	var quotaPlatform string
	RegisterGatewayRoutes(router, &handler.Handlers{
		Gateway: &handler.GatewayHandler{}, OpenAIGateway: &handler.OpenAIGatewayHandler{}, AsyncImage: handler.NewAsyncImageHandler(nil, nil),
	}, middleware.APIKeyAuthMiddleware(func(c *gin.Context) {
		key := &service.APIKey{Group: group, GroupID: &group.ID}
		c.Set(string(middleware.ContextKeyAPIKey), key)
		c.Next()
		quotaPlatform = service.QuotaPlatform(c.Request.Context(), key)
	}), nil, nil, nil, nil, service.NewCompositeRouteResolver(repo), &config.Config{
		Server: config.ServerConfig{MaxRequestBodySize: 128},
		Gateway: config.GatewayConfig{
			MaxBodySize: 1 << 20, TextMaxBodySize: 1 << 20, RequestBodyMemoryBudgetBytes: 1 << 20,
		},
	})
	for _, prefix := range []string{"", "/v1"} {
		for _, route := range []struct{ method, suffix string }{
			{http.MethodPost, "/videos"},
			{http.MethodGet, "/videos"},
			{http.MethodGet, "/videos/video_0123456789abcdef0123456789abcdef"},
			{http.MethodGet, "/videos/video_0123456789abcdef0123456789abcdef/content"},
		} {
			req := httptest.NewRequest(route.method, prefix+route.suffix, strings.NewReader(`{"model":"grok-imagine-video-1.5"}`))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			require.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
			require.Contains(t, w.Body.String(), "Video relay is temporarily unavailable")
			require.Equal(t, service.PlatformOpenAI, quotaPlatform)
			require.Zero(t, repo.reads)
		}
		req := httptest.NewRequest(http.MethodPost, prefix+"/videos", strings.NewReader(`{"model":"grok-imagine-video-1.5","prompt":"`+strings.Repeat("sample ", 40)+`"}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		require.Equal(t, http.StatusRequestEntityTooLarge, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), "128")
		require.Contains(t, w.Body.String(), "请改用图片链接")
		require.Zero(t, repo.reads)
	}
}

type mediaImagesAccountRepo struct {
	service.AccountRepository
	account service.Account
}

func (r mediaImagesAccountRepo) GetByID(context.Context, int64) (*service.Account, error) {
	account := r.account
	return &account, nil
}

func (r mediaImagesAccountRepo) ListSchedulableByPlatform(_ context.Context, platform string) ([]service.Account, error) {
	if platform != r.account.Platform {
		return nil, nil
	}
	return []service.Account{r.account}, nil
}

func (r mediaImagesAccountRepo) ListSchedulableByGroupIDAndPlatform(ctx context.Context, _ int64, platform string) ([]service.Account, error) {
	return r.ListSchedulableByPlatform(ctx, platform)
}

func (r mediaImagesAccountRepo) ListModelAvailabilityCandidates(context.Context, *int64, []string, bool) ([]service.Account, error) {
	return []service.Account{r.account}, nil
}

type mediaImagesTaskStore struct{ tasks sync.Map }

func (s *mediaImagesTaskStore) Save(_ context.Context, task *service.ImageTaskRecord, _ time.Duration) error {
	copy := *task
	s.tasks.Store(task.ID, &copy)
	return nil
}

func (s *mediaImagesTaskStore) CompareAndSwap(_ context.Context, before, after *service.ImageTaskRecord, _ time.Duration) (bool, error) {
	value, _ := s.tasks.Load(before.ID)
	current, ok := value.(*service.ImageTaskRecord)
	if !ok || !reflect.DeepEqual(current, before) {
		return false, nil
	}
	next := *after
	return s.tasks.CompareAndSwap(before.ID, current, &next), nil
}

func (s *mediaImagesTaskStore) Get(_ context.Context, id string) (*service.ImageTaskRecord, error) {
	value, _ := s.tasks.Load(id)
	task, ok := value.(*service.ImageTaskRecord)
	if !ok {
		return nil, service.ErrImageTaskNotFound
	}
	copy := *task
	return &copy, nil
}

type mediaImagesForwarded struct {
	accountID   int64
	path        string
	contentType string
	body        []byte
}

type mediaImagesUpstream struct {
	service.HTTPUpstream
	requests chan mediaImagesForwarded
}

func (u *mediaImagesUpstream) Do(req *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	u.requests <- mediaImagesForwarded{accountID, req.URL.Path, req.Header.Get("Content-Type"), body}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(`{"created":123,"data":[{"url":"https://fixture.invalid/image.png"}]}`))}, nil
}

func TestCompositeImageDefaultThroughAsyncGateway(t *testing.T) {
	const model, image = "gpt-image-2.6-sunburst", "fixture image bytes"
	for _, mapped := range []string{model, "gpt-image-fixture-mapped"} {
		t.Run(mapped, func(t *testing.T) {
			group := &service.Group{ID: 8, Platform: service.PlatformComposite, Status: service.StatusActive, Hydrated: true,
				SubscriptionType: service.SubscriptionTypeStandard, AllowImageGeneration: true, RateMultiplier: 1}
			user := &service.User{ID: 7, Status: service.StatusActive, Balance: 10}
			accounts := mediaImagesAccountRepo{account: service.Account{ID: 17, GroupIDs: []int64{group.ID}, Platform: service.PlatformOpenAI,
				Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true,
				Credentials: map[string]any{"base_url": "https://fixture.invalid/v1", "api_key": "synthetic", "model_mapping": map[string]any{model: mapped}},
			}}
			upstream := &mediaImagesUpstream{requests: make(chan mediaImagesForwarded, 4)}
			cfg := &config.Config{RunMode: config.RunModeSimple, Gateway: config.GatewayConfig{
				MaxBodySize: 1 << 20, TextMaxBodySize: 1 << 20, RequestBodyMemoryBudgetBytes: 1 << 20,
			}}
			billing := service.NewBillingService(cfg, nil)
			cache := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
			t.Cleanup(cache.Stop)
			concurrency := service.NewConcurrencyService(nil)
			keys := service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg)
			openAI := service.NewOpenAIGatewayService(accounts, nil, nil, nil, nil, nil, nil, cfg, nil, concurrency, billing, nil, cache,
				upstream, service.NewDeferredService(accounts, nil, time.Minute), nil, nil, nil, nil, nil, nil, nil)
			gateway := handler.NewOpenAIGatewayHandler(openAI, concurrency, cache, keys, nil, nil, nil, nil, cfg)
			tasks := service.NewImageTaskServiceWithUploader(&mediaImagesTaskStore{}, nil, time.Hour, time.Minute)
			routes := &mediaRouteRepoProbe{}
			resolver := service.NewCompositeRouteResolver(routes)
			service.NewGatewayService(accounts, nil, nil, nil, nil, nil, nil, nil, cfg, nil, nil, nil, nil, nil, nil, nil,
				nil, nil, nil, nil, nil, nil, nil, nil, nil, resolver, nil, nil)
			router := gin.New()
			RegisterGatewayRoutes(router, &handler.Handlers{Gateway: &handler.GatewayHandler{}, OpenAIGateway: gateway, AsyncImage: handler.NewAsyncImageHandler(tasks, gateway)},
				middleware.APIKeyAuthMiddleware(func(c *gin.Context) {
					c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 9, Status: service.StatusActive, UserID: user.ID, User: user, GroupID: &group.ID, Group: group})
					c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: user.ID})
					c.Next()
				}), keys, nil, nil, nil, resolver, cfg)

			for _, edit := range []bool{false, true} {
				for _, explicit := range []bool{false, true} {
					var body bytes.Buffer
					path, contentType := "/v1/images/generations", "application/json"
					if edit {
						path = "/v1/images/edits"
						writer := multipart.NewWriter(&body)
						require.NoError(t, writer.WriteField("prompt", "fixture"))
						if explicit {
							require.NoError(t, writer.WriteField("model", model))
						}
						file, err := writer.CreateFormFile("image", "fixture.png")
						require.NoError(t, err)
						_, err = io.WriteString(file, image)
						require.NoError(t, err)
						require.NoError(t, writer.Close())
						contentType = writer.FormDataContentType()
					} else if explicit {
						_, err := body.WriteString(`{"prompt":"fixture","model":"` + model + `"}`)
						require.NoError(t, err)
					} else {
						_, err := body.WriteString(`{"prompt":"fixture"}`)
						require.NoError(t, err)
					}
					before := routes.reads
					req := httptest.NewRequest(http.MethodPost, path+"/async", &body)
					req.Header.Set("Content-Type", contentType)
					w := httptest.NewRecorder()
					router.ServeHTTP(w, req)
					require.Equal(t, http.StatusAccepted, w.Code, w.Body.String())
					if explicit {
						before++
					}
					require.Equal(t, before, routes.reads)
					location := w.Header().Get("Location")
					require.NotEmpty(t, location)
					require.Eventually(t, func() bool {
						poll := httptest.NewRecorder()
						router.ServeHTTP(poll, httptest.NewRequest(http.MethodGet, location, nil))
						return poll.Code == http.StatusOK && gjson.GetBytes(poll.Body.Bytes(), "status").String() == "completed"
					}, 2*time.Second, 10*time.Millisecond)
					select {
					case sent := <-upstream.requests:
						require.Equal(t, accounts.account.ID, sent.accountID)
						require.Equal(t, path, sent.path)
						if !edit {
							require.Equal(t, mapped, gjson.GetBytes(sent.body, "model").String())
							continue
						}
						_, params, err := mime.ParseMediaType(sent.contentType)
						require.NoError(t, err)
						form, err := multipart.NewReader(bytes.NewReader(sent.body), params["boundary"]).ReadForm(64 << 10)
						require.NoError(t, err)
						require.Equal(t, []string{mapped}, form.Value["model"])
						require.Len(t, form.File["image"], 1)
						file, err := form.File["image"][0].Open()
						require.NoError(t, err)
						contents, err := io.ReadAll(file)
						require.NoError(t, err)
						require.NoError(t, file.Close())
						require.NoError(t, form.RemoveAll())
						require.Equal(t, image, string(contents))
					default:
						t.Fatal("completed async image task made no upstream request")
					}
				}
			}
		})
	}
}
