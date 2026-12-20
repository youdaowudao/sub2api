//go:build unit && !red_old

package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGeminiImageCapabilitiesInferNativeOperations(t *testing.T) {
	const bitmap = `{"inlineData":{"mimeType":"image/png","data":"cGlj"}}`
	const mask = `{"inline_data":{"mime_type":"image/png","data":"bWFzaw=="},"image_metadata":{"reference_type":"MASK"}}`
	const unknown = `{"fileData":{"mimeType":"image/avif","fileUri":"files/unknown"}}`
	for _, tc := range []struct {
		name, parts, config string
		headers             []string
		want                []string
	}{
		{"standard 4K", `{"text":"x"}`, `{"imageSize":"4K"}`, nil, []string{"output_4k"}},
		{"standard 8K multi", bitmap + "," + bitmap, `{"imageSize":"8K"}`, nil, []string{"output_8k", "multi_reference"}},
		{"dynamic tier", bitmap, `{"image_size":" 6.5K "}`, nil, []string{"output_6_5k"}},
		{"transparent generation", `{"text":"x"}`, `{"background":"TRANSPARENT"}`, nil, []string{"transparent_generate"}},
		{"transparent edit and intent", bitmap, `{"background":"TRANSPARENT"}`, []string{"transparent_cutout, transparent_recolor", "transparent_8k_input,transparent_cutout"}, []string{"transparent_edit", "transparent_cutout", "transparent_recolor", "transparent_8k_input"}},
		{"upscale", bitmap, `{"task":"UPSCALE","imageSize":"8K"}`, nil, []string{"upscale", "upscale_8k"}},
		{"mask", bitmap + "," + mask, `{"imageSize":"8K","background":"TRANSPARENT"}`, nil, []string{"mask_edit", "mask_8k"}},
		{"text SVG", `{"text":"x"}`, `{"task":"SVG_LAYERING","imageSize":"8K"}`, []string{"svg_text_id,svg_embedded_image_id", "svg_xml_edit"}, []string{"svg_from_text", "svg_text_id", "svg_embedded_image_id", "svg_xml_edit"}},
		{"bitmap SVG", bitmap, `{"task":"SVG_LAYERING"}`, []string{"svg_image_id,svg_from_image"}, []string{"svg_from_image", "svg_image_id"}},
		{"unknown attachment", unknown, `{"task":"SVG_LAYERING"}`, nil, nil},
		{"unknown transparent attachment", unknown, `{"background":"TRANSPARENT"}`, nil, nil},
		{"unknown operation", bitmap + "," + bitmap, `{"task":"NEW_TASK","imageSize":"8K","background":"TRANSPARENT"}`, []string{"png_layers,custom_id"}, []string{"png_layers", "custom_id"}},
		{"unknown size", bitmap, `{"imageSize":"new-size"}`, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := fmt.Sprintf(`{"contents":[{"role":"user","parts":[%s]}],"generationConfig":{"responseModalities":["IMAGE"],"imageConfig":%s}}`, tc.parts, tc.config)
			r, err := ParseGeminiImageCapabilities(tc.headers, []byte(body), "nano-banana-3")
			require.NoError(t, err)
			require.ElementsMatch(t, tc.want, r.required)
			require.True(t, r.Independent())
		})
	}
	for _, body := range []string{
		`{"contents":[{"role":"model","parts":[` + bitmap + `]},{"role":"user","parts":[{"text":"update"}]}],"generation_config":{"response_modalities":[2],"image_config":{"task":"SVG_LAYERING"}}}`,
		`{"cachedContent":"cachedContents/synthetic","generationConfig":{"responseModalities":["IMAGE"],"imageConfig":{"background":"TRANSPARENT"}}}`,
	} {
		r, err := ParseGeminiImageCapabilities(nil, []byte(body), "banana")
		require.NoError(t, err)
		require.Empty(t, r.required)
	}
	r, err := ParseGeminiImageCapabilities(nil, []byte(`{"contents":[{"role":"model","parts":[`+bitmap+`,`+bitmap+`]},{"role":"user","parts":[`+bitmap+`]}],"generationConfig":{"responseModalities":["IMAGE"]}}`), "banana")
	require.NoError(t, err)
	require.Empty(t, r.required, "historical output must not count as ordinary references")
	require.False(t, r.Independent())
	r, err = ParseGeminiImageCapabilities(nil, []byte(`{"contents":[{"parts":[{"thoughtSignature":"synthetic"}]}],"generationConfig":{"responseModalities":["IMAGE"]}}`), "banana")
	require.NoError(t, err)
	require.False(t, r.Independent())

	for _, bad := range []string{"Uppercase", "svg-id", "foo bar", "foo/other"} {
		_, err := ParseGeminiImageCapabilities([]string{bad}, nil, "banana")
		require.Error(t, err)
	}
	r, err = ParseGeminiImageCapabilities([]string{" , ", "new_id,new_id"}, []byte(`{"contents":[]}`), "banana")
	require.NoError(t, err)
	require.Equal(t, []string{"new_id"}, r.required)
}

func capabilityAccount(id int64, priority int, allowed *bool) *Account {
	account := &Account{ID: id, Platform: PlatformGemini, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Priority: priority, Concurrency: 2,
		GroupIDs: []int64{22}, AccountGroups: []AccountGroup{{AccountID: id, GroupID: 22}},
		Credentials: map[string]any{"model_mapping": map[string]any{"short": "actual", "long": "actual", "other": "different"}},
	}
	if allowed != nil {
		account.Extra = map[string]any{AccountExtraGeminiImageCapabilities: map[string]any{"actual": map[string]any{"svg_image_id": *allowed}}}
	}
	return account
}

func TestGeminiImageCapabilitySelectOnlyFiltersOriginalCandidates(t *testing.T) {
	denied, allowed := false, true
	groupID := int64(22)
	for _, loadAware := range []bool{false, true} {
		t.Run(fmt.Sprintf("load-aware=%t", loadAware), func(t *testing.T) {
			a, b, c := capabilityAccount(1, 1, &denied), capabilityAccount(2, 2, nil), capabilityAccount(3, 3, &allowed)
			cache := &snapshotHydrationCache{snapshot: []*Account{a, b, c}, accounts: map[int64]*Account{1: a, 2: b, 3: c}}
			mockLoad := &mockConcurrencyCache{}
			svc := &GatewayService{
				schedulerSnapshot:  NewSchedulerSnapshotService(cache, nil, nil, nil, nil),
				groupRepo:          &mockGroupRepoForGateway{groups: map[int64]*Group{groupID: {ID: groupID, Platform: PlatformGemini, Status: StatusActive, Hydrated: true}}},
				cache:              &mockGatewayCacheForPlatform{sessionBindings: map[string]int64{"sticky": 1}},
				concurrencyService: NewConcurrencyService(mockLoad),
				cfg:                &config.Config{Gateway: config.GatewayConfig{Scheduling: config.GatewaySchedulingConfig{LoadBatchEnabled: loadAware}}},
			}
			r, err := ParseGeminiImageCapabilities([]string{"svg_image_id"}, nil, "short")
			require.NoError(t, err)
			ctx := WithGeminiImageCapabilities(context.Background(), r)
			selectAccount := func(ctx context.Context, session string, excluded map[int64]struct{}) *AccountSelectionResult {
				t.Helper()
				result, err := svc.SelectAccountWithLoadAwareness(ctx, &groupID, session, "short", excluded, "", 0)
				require.NoError(t, err)
				if result.ReleaseFunc != nil {
					result.ReleaseFunc()
				}
				return result
			}
			original := selectAccount(context.Background(), "", map[int64]struct{}{1: {}})
			filtered := selectAccount(ctx, "", nil)
			require.Equal(t, original.Account.ID, filtered.Account.ID)
			require.EqualValues(t, 2, filtered.Account.ID, "unconfigured gets no lower priority than true")
			require.Equal(t, original.Acquired, filtered.Acquired)

			b.Priority, c.Priority = 3, 2
			require.EqualValues(t, 3, selectAccount(ctx, "", nil).Account.ID)
			require.EqualValues(t, 1, selectAccount(context.Background(), "", nil).Account.ID)
			require.EqualValues(t, 3, selectAccount(ctx, "sticky", nil).Account.ID, "sticky candidate still encounters the capability gate")

			mockLoad.acquireResults = map[int64]bool{2: false, 3: false}
			busy := selectAccount(ctx, "", nil)
			ordinaryBusy := selectAccount(context.Background(), "", map[int64]struct{}{1: {}})
			require.False(t, busy.Acquired)
			require.Equal(t, ordinaryBusy.Account.ID, busy.Account.ID)
			require.Equal(t, ordinaryBusy.WaitPlan, busy.WaitPlan)

			b.Extra = capabilityAccount(2, 3, &denied).Extra
			c.Extra = capabilityAccount(3, 2, &denied).Extra
			_, err = svc.SelectAccountWithLoadAwareness(ctx, &groupID, "", "short", nil, "", 0)
			require.ErrorIs(t, err, ErrGeminiImageCapabilityUnavailable)

			// An obsolete capability configuration for an unsupported model
			// must not turn the old model-unavailable diagnosis into a new
			// capability error simply because a sticky binding exists.
			a.Extra = map[string]any{AccountExtraGeminiImageCapabilities: map[string]any{"unlisted": map[string]any{"svg_image_id": false}}}
			svc.cache.(*mockGatewayCacheForPlatform).sessionBindings["obsolete"] = a.ID
			r, err = ParseGeminiImageCapabilities([]string{"svg_image_id"}, nil, "unlisted")
			require.NoError(t, err)
			_, err = svc.SelectAccountWithLoadAwareness(WithGeminiImageCapabilities(context.Background(), r), &groupID, "obsolete", "unlisted", nil, "", 0)
			require.ErrorIs(t, err, ErrNoAvailableAccounts)
			require.NotErrorIs(t, err, ErrGeminiImageCapabilityUnavailable)
		})
	}
}

func TestGeminiImageCapabilityUsesPreparedModelAndHydration(t *testing.T) {
	denied := false
	account := capabilityAccount(1, 1, &denied)
	svc := &GatewayService{schedulerSnapshot: NewSchedulerSnapshotService(&snapshotHydrationCache{accounts: map[int64]*Account{1: account}}, nil, nil, nil, nil)}
	for _, alias := range []string{"short", "long"} {
		r, err := ParseGeminiImageCapabilities([]string{"svg_image_id"}, nil, alias)
		require.NoError(t, err)
		ctx := WithGeminiImageCapabilities(context.Background(), r)
		require.False(t, svc.GeminiImageCapabilityAccountEligible(ctx, account))
		_, err = svc.hydrateSelectedAccount(ctx, nil, capabilityAccount(1, 1, nil), "other")
		require.ErrorIs(t, err, ErrGeminiImageCapabilityUnavailable)
	}
	r, err := ParseGeminiImageCapabilities([]string{"svg_image_id"}, nil, "other")
	require.NoError(t, err)
	require.True(t, svc.GeminiImageCapabilityAccountEligible(WithGeminiImageCapabilities(context.Background(), r), account))
	legacy := capabilityAccount(4, 1, &denied)
	legacy.Credentials["model_mapping"] = map[string]any{"short": " actual "}
	r, err = ParseGeminiImageCapabilities([]string{"svg_image_id"}, nil, "short")
	require.NoError(t, err)
	require.False(t, svc.GeminiImageCapabilityAccountEligible(WithGeminiImageCapabilities(context.Background(), r), legacy))
}

func TestGeminiImageCapabilityFallbackPreservesSharedPreference(t *testing.T) {
	for _, prelearn := range []bool{false, true} {
		t.Run(fmt.Sprint(prelearn), func(t *testing.T) {
			account := geminiFallbackTestAccount()
			account.Credentials["api_key"] = "synthetic"
			account.Extra[AccountExtraGeminiImageCapabilities] = map[string]any{"A": map[string]any{"special": false}}
			upstream := &geminiFallbackHTTPStub{geminiSequenceUpstreamStub: geminiSequenceUpstreamStub{responses: []geminiSequenceUpstreamResponse{{200, fallbackOK}, {200, fallbackOK}}}}
			repo := &errorPolicyRepoStub{}
			cfg := &config.Config{}
			rate := NewRateLimitService(repo, nil, cfg, nil, nil)
			svc := &GeminiMessagesCompatService{accountRepo: repo, rateLimitService: rate, httpUpstream: upstream, cfg: cfg}
			ctx := WithGeminiModelFallback(context.Background(), true)
			key := account.geminiFallbackKey("flash")
			if prelearn {
				a, epoch := rate.geminiFallbackPreferences.choose(key, []string{"A", "B"})
				rate.geminiFallbackPreferences.success(key, a, epoch)
			}
			previous := rate.geminiFallbackPreferences.preferred(key)
			r, err := ParseGeminiImageCapabilities([]string{"special"}, nil, "flash")
			require.NoError(t, err)
			capCtx := WithGeminiImageCapabilities(ctx, r)
			gateway := &GatewayService{rateLimitService: rate}
			require.True(t, gateway.GeminiImageCapabilityAccountEligible(capCtx, account))
			run := func(ctx context.Context) *ForwardResult {
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/flash:generateContent", nil).WithContext(ctx)
				c.Request.Header.Set(GeminiImageCapabilitiesHeader, "special")
				result, err := svc.ForwardNative(ctx, c, account, "flash", "generateContent", false, []byte(geminiTransportTestNativeBody))
				require.NoError(t, err)
				return result
			}
			require.Equal(t, "B", run(capCtx).UpstreamModel)
			require.Equal(t, previous, rate.geminiFallbackPreferences.preferred(key), "capability substitution must not train shared preference")
			require.Equal(t, "A", run(ctx).UpstreamModel)
		})
	}
}

func TestGeminiImageCapabilityConfigValidation(t *testing.T) {
	require.NoError(t, validateGeminiImageCapabilitiesExtra(nil))
	require.NoError(t, validateGeminiImageCapabilitiesExtra(map[string]any{AccountExtraGeminiImageCapabilities: map[string]any{"new-model": map[string]any{"custom_id": false, "svg_image_id": true}}}))
	require.Error(t, validateGeminiImageCapabilitiesExtra(map[string]any{AccountExtraGeminiImageCapabilities: map[string]any{"new-model": map[string]any{"custom_id": "false"}}}))
}

func TestGeminiImageCapabilityHeaderStaysOnGateway(t *testing.T) {
	account := geminiDefaultPolicyAPIKeyAccount()
	body := []byte(`{"contents":[{"role":"user","parts":[{"text":"draw"}]}],"generationConfig":{"responseModalities":["IMAGE"],"imageConfig":{"imageSize":"4K"}}}`)
	r, err := ParseGeminiImageCapabilities([]string{"custom_id"}, body, "nano-banana-3")
	require.NoError(t, err)
	svc, upstream := newGeminiSkippedWriteService(http.StatusOK, fallbackOK)
	ctx := WithGeminiImageCapabilities(context.Background(), r)
	c := newGeminiImageTestContext(t)
	c.Request.Header.Set(GeminiImageCapabilitiesHeader, "custom_id")
	_, err = svc.ForwardNative(ctx, c, account, "nano-banana-3", "generateContent", false, body)
	require.NoError(t, err)
	require.Empty(t, upstream.lastReq.Header.Get(GeminiImageCapabilitiesHeader))
	actual, err := io.ReadAll(upstream.lastReq.Body)
	require.NoError(t, err)
	require.JSONEq(t, string(body), string(actual))
}
