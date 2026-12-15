//go:build unit && !red_old

package service

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestVideoRelayReferenceRequestAndWireFormats(t *testing.T) {
	req, failure := ParseVideoRelayRequest("application/json", []byte(`{"model":"fixture","prompt":"  use @图片2  ","images":[" HTTPS://example.invalid/a.png ","data:image/png;base64,YQ==","YWI="],"videos":["https://example.invalid/v.mp4"],"audios":["https://example.invalid/a.mp3"],"aspect_ratio":"16:9"}`))
	require.Nil(t, failure)
	require.Equal(t, "  use @图片2  ", req.Prompt)
	require.Equal(t, []string{"https://example.invalid/a.png", "data:image/png;base64,YQ==", "YWI="}, req.Images)
	require.Equal(t, VideoRelayReferenceSummary{Images: 3, Videos: 1, Audios: 1, InlineCount: 2, InlineBytes: len(req.Images[1]) + 1 + len(req.Images[2]), MaxImageBytes: 2, TotalImageBytes: 3}, req.References)
	require.True(t, req.References.HasReferenceVideo())
	task := &VideoRelayTask{UpstreamModel: "real-fixture", Seconds: 5, Resolution: "720p"}
	raw, err := BuildVideoRelaySubmitBody(req, task, VideoRelayReferenceArrays)
	require.NoError(t, err)
	require.Equal(t, len(raw), cap(raw), "builder retains exactly one correctly sized buffer")
	var body map[string]any
	require.NoError(t, json.Unmarshal(raw, &body))
	require.Equal(t, []any{"https://example.invalid/a.png", "data:image/png;base64,YQ==", "YWI="}, body["images"])
	require.Equal(t, []any{"https://example.invalid/v.mp4"}, body["videos"])
	require.Equal(t, []any{"https://example.invalid/a.mp3"}, body["audios"])
	require.Equal(t, "real-fixture", body["model"])
	require.Equal(t, "5", body["seconds"])
	require.Equal(t, "720p", body["resolution"])
	require.Equal(t, req.Prompt, body["prompt"])
	require.Equal(t, "16:9", body["aspect_ratio"])
	require.NotContains(t, body, "reference_images")
	require.NotContains(t, body, "image")
	require.NotContains(t, string(req.ModerationBody()), "example.invalid")
	require.NotContains(t, string(req.ModerationBody()), "base64")
	_, err = BuildVideoRelaySubmitBody(req, task, VideoRelayReferenceFrames)
	require.Error(t, err)

	frameReq, failure := ParseVideoRelayRequest("application/json", []byte(`{"model":"fixture","prompt":"@图片2","first_frame":"https://example.invalid/first.png","last_frame":"YWJj"}`))
	require.Nil(t, failure)
	require.Equal(t, 2, frameReq.References.ImageCount())
	require.Equal(t, 3, frameReq.References.TotalImageBytes)
	raw, err = BuildVideoRelaySubmitBody(frameReq, task, VideoRelayReferenceFrames)
	require.NoError(t, err)
	body = nil
	require.NoError(t, json.Unmarshal(raw, &body))
	require.Equal(t, "https://example.invalid/first.png", body["image"])
	require.Equal(t, "YWJj", body["last_frame"])
	require.NotContains(t, body, "images")
	require.NotContains(t, body, "reference_images")
	_, err = BuildVideoRelaySubmitBody(frameReq, task, VideoRelayReferenceArrays)
	require.Error(t, err)
	raw, err = BuildVideoRelaySubmitBody(VideoRelayRequest{Prompt: "fixture", Images: []string{"https://example.invalid/first.png"}}, task, VideoRelayReferenceFrames)
	require.NoError(t, err)
	body = nil
	require.NoError(t, json.Unmarshal(raw, &body))
	require.Equal(t, []any{"https://example.invalid/first.png"}, body["reference_images"])
	require.NotContains(t, body, "image")
	empty, failure := ParseVideoRelayRequest("application/json", []byte(`{"model":"fixture","prompt":"plain","videos":[],"audios":[]}`))
	require.Nil(t, failure)
	require.False(t, empty.References.HasReferenceVideo())
	raw, err = BuildVideoRelaySubmitBody(empty, task, VideoRelayReferenceArrays)
	require.NoError(t, err)
	require.JSONEq(t, `{"model":"real-fixture","prompt":"plain","seconds":"5","resolution":"720p"}`, string(raw))
}

func TestVideoRelayReferenceRequestLocalValidation(t *testing.T) {
	for _, tc := range []struct{ name, fields, contains string }{
		{"dual input", `,"images":["https://example.invalid/a"],"input_reference":"https://example.invalid/b"`, "不能同时使用"},
		{"empty images", `,"images":[]`, "图片"},
		{"non-string", `,"videos":[123]`, "HTTP或HTTPS"},
		{"null", `,"audios":null`, "HTTP或HTTPS"},
		{"inline audio", `,"audios":["YQ=="]`, "HTTP或HTTPS"},
		{"inline video", `,"videos":["YQ=="]`, "HTTP或HTTPS"},
		{"malformed base64", `,"images":["Yh=="]`, "Base64"},
		{"newline base64", `,"images":["YQ==\n"]`, "Base64"},
		{"bad padding", `,"images":["YQ="]`, "Base64"},
		{"bad mime", `,"images":["data:image/svg+xml;base64,YQ=="]`, "Base64"},
		{"tail alone", `,"last_frame":"https://example.invalid/a"`, "首帧"},
		{"frame mixed", `,"first_frame":"YQ==","audios":["https://example.invalid/a"]`, "不能混用"},
		{"image ordinal zero", `,"images":["YQ=="],"prompt":"@图片0"`, "图片编号"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"model":"fixture","prompt":"plain"` + tc.fields + "}"
			if tc.name == "image ordinal zero" {
				body = `{"model":"fixture","images":["YQ=="],"prompt":"@图片0"}`
			}
			_, failure := ParseVideoRelayRequest("application/json", []byte(body))
			require.NotNil(t, failure)
			require.Equal(t, http.StatusBadRequest, failure.Status)
			require.Contains(t, failure.Message, tc.contains)
			require.NotContains(t, failure.Message, "example.invalid")
			require.Contains(t, failure.Message, "本次未提交、未扣费")
		})
	}
	for _, prompt := range []string{"@图片2", "@图片" + strings.Repeat("9", 150)} {
		raw, err := json.Marshal(map[string]any{"model": "fixture", "prompt": prompt, "images": []string{"YQ=="}})
		require.NoError(t, err)
		_, failure := ParseVideoRelayRequest("application/json", raw)
		require.NotNil(t, failure)
		require.Contains(t, failure.Message, "实际图片数（1）")
	}
	images := make([]string, 31)
	for i := range images {
		images[i] = "https://example.invalid/image"
	}
	raw, err := json.Marshal(map[string]any{"model": "fixture", "prompt": "plain", "images": images})
	require.NoError(t, err)
	_, failure := ParseVideoRelayRequest("application/json", raw)
	require.NotNil(t, failure)
	require.Contains(t, failure.Message, "本次至少提供31份")
}

func fixtureVideoRelayReferenceAccount(id int64, row map[string]any) Account {
	a := fullRelayAccount(id)
	a.Priority = int(id)
	a.GroupIDs = []int64{10}
	a.Credentials["model_mapping"] = map[string]any{"public": "base-video"}
	if row == nil {
		row = map[string]any{}
	}
	row["resolutions"] = []string{"720p", "1440p"}
	row["min_seconds"] = 5
	row["max_seconds"] = 10
	row["default_seconds"] = 5
	a.Credentials[OpenAIVideoRelayCredentialsKey] = row
	return a
}

func TestVideoRelayReferenceLimitsNormalizeInheritAndProject(t *testing.T) {
	baseLimits := map[string]any{"max_images": 2, "max_videos": 1, "max_audios": 1, "max_total": 4, "allow_image_base64": true, "image_base64_max_bytes": 100, "base64_total_max_bytes": 150, "reference_resolutions": []string{"720p"}}
	a := fixtureVideoRelayReferenceAccount(1, map[string]any{
		"reference_format": "arrays", "reference_limits": baseLimits,
		"reference_upstream_limits": map[string]any{"video_min_seconds": 0.5, "video_max_seconds": 6, "video_total_le_output": true, "audio_total_max_seconds": nil},
		"model_overrides":           map[string]any{"inherited": map[string]any{"default_seconds": 10}, "zero": map[string]any{"reference_limits": map[string]any{}}},
	})
	require.NoError(t, NormalizeOpenAIVideoRelayCredentials(a.Platform, a.Type, a.Credentials))
	settings, ok := a.VideoRelaySettingsForModel("inherited")
	require.True(t, ok)
	require.Equal(t, 10, settings.DefaultSeconds)
	require.Equal(t, VideoRelayReferenceArrays, settings.referenceFormat())
	require.Equal(t, 2, settings.ReferenceLimits.MaxImages)
	summary := VideoRelayReferenceSummary{Images: 2, Videos: 1, Audios: 1, InlineCount: 2, InlineBytes: 208, MaxImageBytes: 75, TotalImageBytes: 150}
	require.Nil(t, ValidateVideoRelayReferences(summary, settings, "720p"))
	require.NotNil(t, ValidateVideoRelayReferences(summary, settings, "1440p"))
	summary.TotalImageBytes++
	summary.MaxImageBytes++
	failure := ValidateVideoRelayReferences(summary, settings, "720p")
	require.NotNil(t, failure)
	require.Equal(t, http.StatusRequestEntityTooLarge, failure.Status)
	require.Contains(t, failure.Message, "150")
	require.NotNil(t, ValidateVideoRelayReferences(VideoRelayReferenceSummary{Audios: 1}, settings, "720p"))
	zero, ok := a.VideoRelaySettingsForModel("zero")
	require.True(t, ok)
	require.NotNil(t, zero.ReferenceLimits, "explicit all-zero overrides must not inherit defaults")
	require.Zero(t, zero.ReferenceLimits.MaxImages)
	require.Nil(t, ValidateVideoRelayReferences(VideoRelayReferenceSummary{}, zero, "720p"))
	require.NotNil(t, ValidateVideoRelayReferences(VideoRelayReferenceSummary{Images: 1}, zero, "720p"))
	projection := VideoRelaySchedulerProjection(a.Credentials[OpenAIVideoRelayCredentialsKey])
	raw, err := json.Marshal(projection)
	require.NoError(t, err)
	require.Contains(t, string(raw), "reference_limits")
	require.Contains(t, string(raw), "reference_upstream_limits")
	projected := a
	projected.Credentials = maps.Clone(a.Credentials)
	projected.Credentials[OpenAIVideoRelayCredentialsKey] = projection
	got, ok := projected.VideoRelaySettingsForModel("inherited")
	require.True(t, ok)
	require.Equal(t, settings, got)
	require.True(t, HasVideoRelayAdminExtensions(a.Credentials))
	simple := StripVideoRelayAdminSettings(a.Credentials)
	require.False(t, HasVideoRelayAdminExtensions(simple))
	PreserveVideoRelayExtensions(simple, a.Credentials)
	require.True(t, HasVideoRelayAdminExtensions(simple))
}

func TestVideoRelayIndependentFirstFrameAndInvalidConfigs(t *testing.T) {
	frame := map[string]any{"allow_first_frame": true, "max_total": 1, "reference_resolutions": []string{"720p"}}
	a := fixtureVideoRelayReferenceAccount(1, map[string]any{"reference_format": "frame_and_references", "reference_limits": frame})
	require.NoError(t, NormalizeOpenAIVideoRelayCredentials(a.Platform, a.Type, a.Credentials))
	settings, ok := a.OpenAIVideoRelaySettings()
	require.True(t, ok)
	require.Zero(t, settings.ReferenceLimits.MaxImages)
	require.Nil(t, ValidateVideoRelayReferences(VideoRelayReferenceSummary{FirstFrame: true}, settings, "720p"))
	require.NotNil(t, ValidateVideoRelayReferences(VideoRelayReferenceSummary{Images: 1}, settings, "720p"))
	require.NotNil(t, ValidateVideoRelayReferences(VideoRelayReferenceSummary{FirstFrame: true, LastFrame: true}, settings, "720p"))
	legacy := fixtureVideoRelayReferenceAccount(2, nil)
	settings, ok = legacy.OpenAIVideoRelaySettings()
	require.True(t, ok)
	require.Nil(t, settings.ReferenceLimits)
	require.Nil(t, ValidateVideoRelayReferences(VideoRelayReferenceSummary{Images: 1}, settings, "1440p"))
	require.NotNil(t, ValidateVideoRelayReferences(VideoRelayReferenceSummary{Images: 2}, settings, "720p"))
	for _, row := range []map[string]any{
		{"reference_format": "other"},
		{"reference_format": nil},
		{"reference_limits": nil},
		{"reference_limits": map[string]any{"max_images": nil}},
		{"reference_limits": map[string]any{"max_images": 31}},
		{"reference_limits": map[string]any{"max_image": 1}},
		{"reference_limits": map[string]any{"max_images": 1, "max_total": 1}},
		{"reference_limits": map[string]any{"max_images": 1, "max_total": 1, "reference_resolutions": []string{"480p"}}},
		{"reference_limits": map[string]any{"allow_first_frame": true, "max_total": 1, "reference_resolutions": []string{"720p"}}},
		{"reference_format": "frame_and_references", "reference_limits": map[string]any{"max_videos": 1, "max_total": 1, "reference_resolutions": []string{"720p"}}},
		{"reference_format": "frame_and_references", "reference_limits": map[string]any{"allow_last_frame": true, "max_total": 2, "reference_resolutions": []string{"720p"}}},
		{"reference_format": "frame_and_references", "reference_limits": map[string]any{"allow_first_frame": true, "allow_last_frame": true, "max_total": 1, "reference_resolutions": []string{"720p"}}},
		{"reference_limits": map[string]any{"max_audios": 1, "max_total": 1, "require_image_or_video": true, "reference_resolutions": []string{"720p"}}},
		{"reference_limits": map[string]any{"max_images": 1, "max_total": 1, "allow_image_base64": true, "base64_total_max_bytes": 100, "reference_resolutions": []string{"720p"}}},
		{"reference_upstream_limits": map[string]any{"video_min_seconds": 5, "video_max_seconds": 2}},
		{"reference_upstream_limits": map[string]any{"unknown": 1}},
		{"model_overrides": map[string]any{"base-video": map[string]any{"reference_format": "arrays"}}},
	} {
		a := fixtureVideoRelayReferenceAccount(3, row)
		require.Error(t, NormalizeOpenAIVideoRelayCredentials(a.Platform, a.Type, a.Credentials), row)
	}
}

func fixtureRelayReferenceRule(resolution, unit string, amount float64, withVideo bool) VideoRelayPriceRule {
	r := relayRule(resolution, unit, 5, 10, amount)
	r.HasReferenceVideo = withVideo
	return r
}

func TestVideoRelayReferencePricingAndCandidateSelection(t *testing.T) {
	for _, advanced := range []string{"false", "true"} {
		t.Run(advanced, func(t *testing.T) {
			resetOpenAIAdvancedSchedulerSettingCacheForTest()
			defer resetOpenAIAdvancedSchedulerSettingCacheForTest()
			first := fixtureVideoRelayReferenceAccount(1, map[string]any{"cost_rules": []VideoRelayPriceRule{fixtureRelayReferenceRule("", VideoRelayPricePerItem, 0.5, false)}})
			second := fixtureVideoRelayReferenceAccount(2, map[string]any{"reference_limits": map[string]any{"max_images": 2, "max_videos": 1, "max_total": 3, "reference_resolutions": []string{"720p", "1440p"}},
				"cost_rules": []VideoRelayPriceRule{fixtureRelayReferenceRule("", VideoRelayPricePerItem, 9, false), fixtureRelayReferenceRule("", VideoRelayPricePerItem, 0, true)}})
			group := &Group{ID: 10, Platform: PlatformOpenAI, RateMultiplier: 1, VideoRateIndependent: true, VideoRateMultiplier: 2, ModelPricing: []ChannelModelPricing{{Models: []string{"public"}, BillingMode: BillingModeVideo, VideoRules: []VideoRelayPriceRule{fixtureRelayReferenceRule("", VideoRelayPricePerItem, 1, false), fixtureRelayReferenceRule("", VideoRelayPricePerSecond, 0.5, true), fixtureRelayReferenceRule("720p", VideoRelayPricePerItem, 7, true)}}}}
			cfg := &config.Config{}
			cfg.Gateway.Scheduling.LoadBatchEnabled = true
			cfg.Gateway.OpenAIWS.LBTopK = 1
			cfg.Gateway.OpenAIWS.SchedulerScoreWeights.Priority = 1
			billing := &BillingService{}
			gateway := &OpenAIGatewayService{cfg: cfg, accountRepo: schedulerTestOpenAIAccountRepo{accounts: []Account{first, second}}, rateLimitService: newOpenAIAdvancedSchedulerRateLimitService(advanced), billingService: billing, resolver: NewModelPricingResolver(nil, billing)}
			svc := &VideoRelayService{gateway: gateway}
			key := &APIKey{ID: 1, UserID: 1, Group: group, GroupID: &group.ID}
			for _, tc := range []struct {
				res          string
				videos       []string
				amount, cost float64
				account      int64
			}{
				{"720p", nil, 2, 0.5, 1},
				{"720p", []string{"https://example.invalid/video"}, 14, 0, 2},
				{"1440p", []string{"https://example.invalid/video"}, 5, 0, 2},
			} {
				// The same model, output seconds and original route selection,
				// differing only by actual reference presence/resolution.
				req := VideoRelayRequest{Model: "public", Prompt: "fixture", Seconds: 5, Resolution: tc.res, Videos: tc.videos}
				_, task, release, failure := svc.selectRoute(context.Background(), key, req)
				releaseVideoRelaySlot(release)
				require.Nil(t, failure)
				require.NotNil(t, task)
				require.Equal(t, tc.account, task.AccountID)
				require.InDelta(t, tc.amount, task.HoldAmount, 1e-8)
				require.NotNil(t, task.UpstreamCost)
				require.InDelta(t, tc.cost, *task.UpstreamCost, 1e-8)
			}
			req := VideoRelayRequest{Model: "public", Prompt: "fixture", Seconds: 5, Resolution: "720p", Videos: []string{"https://example.invalid/video"}}
			with := true
			group.VideoPresentation = map[string]VideoModelPresentation{"public": {PausedSpecs: []VideoSpecPause{{"720p", 5, 5, &with}}}}
			_, blocked, unlock, denial := svc.selectRoute(context.Background(), key, req)
			releaseVideoRelaySlot(unlock)
			require.Nil(t, blocked)
			require.NotNil(t, denial)
			require.Equal(t, http.StatusForbidden, denial.Status)
			require.Contains(t, denial.Message, "已暂停销售")
			group.VideoPresentation = nil
			legacyPrice := 1.0
			group.ModelPricing[0].VideoRules = nil
			group.ModelPricing[0].PerRequestPrice = &legacyPrice
			_, task, release, failure := svc.selectRoute(context.Background(), key, req)
			releaseVideoRelaySlot(release)
			require.Nil(t, task)
			require.NotNil(t, failure)
			require.Equal(t, http.StatusBadRequest, failure.Status)
			require.Equal(t, relayReferenceVideoPriceMissingMessage, failure.Message)
			cost, err := first.EstimateVideoRelayAccountCost("base-video", "720p", 5, true)
			require.NoError(t, err)
			require.Nil(t, cost, "no fallback from true to false cost")
		})
	}
}

func TestVideoRelayReferencePriceWarningsUsePossibleConditions(t *testing.T) {
	a := fixtureVideoRelayReferenceAccount(1, map[string]any{"reference_limits": map[string]any{"max_videos": 1, "max_total": 1, "require_image_or_video": true, "reference_resolutions": []string{"720p"}},
		"cost_rules": []VideoRelayPriceRule{fixtureRelayReferenceRule("", VideoRelayPricePerItem, 2, true), fixtureRelayReferenceRule("", VideoRelayPricePerItem, 40, false)}})
	quote := VideoRelayQuoteGroup{ID: 10, Platform: PlatformOpenAI, RateMultiplier: 1, ModelPricing: []ChannelModelPricing{{Models: []string{"public"}, BillingMode: BillingModeVideo, VideoRules: []VideoRelayPriceRule{fixtureRelayReferenceRule("", VideoRelayPricePerItem, 1, true), fixtureRelayReferenceRule("", VideoRelayPricePerItem, 1, false)}}}}
	warnings := CompareVideoRelayPrices(VideoRelayQuoteFromAccount(&a), quote)
	require.Len(t, warnings, 1)
	w := warnings[0]
	require.NotNil(t, w.HasReferenceVideo)
	require.True(t, *w.HasReferenceVideo)
	require.Equal(t, "720p", w.Resolution)
	require.Equal(t, "below_threshold", w.Reason)
	require.Equal(t, 2.0, *w.CostAmount)
	// Old single-image account with true rules in the group cannot emit a
	// warning for a condition that its route does not support.
	legacy := fixtureVideoRelayReferenceAccount(2, map[string]any{"cost_rules": []VideoRelayPriceRule{fixtureRelayReferenceRule("", VideoRelayPricePerItem, 2, false)}})
	warnings = CompareVideoRelayPrices(VideoRelayQuoteFromAccount(&legacy), quote)
	require.Len(t, warnings, 2)
	for _, w := range warnings {
		require.NotNil(t, w.HasReferenceVideo)
		require.False(t, *w.HasReferenceVideo)
		require.Equal(t, "below_threshold", w.Reason)
	}
}

func TestVideoRelayReferenceDecodedByteLimits(t *testing.T) {
	t.Run("strict single decimal MB boundary", func(t *testing.T) {
		encoded := strings.Repeat("A", 40_000_000)
		_, failure := SummarizeVideoRelayReferences(VideoRelayRequest{Prompt: "fixture", Images: []string{encoded}})
		require.NotNil(t, failure)
		require.Equal(t, http.StatusRequestEntityTooLarge, failure.Status)
		require.Contains(t, failure.Message, "29999999")
	})
	t.Run("aggregate actual decoded bytes", func(t *testing.T) {
		encoded := strings.Repeat("A", 34*1024*1024)
		_, failure := SummarizeVideoRelayReferences(VideoRelayRequest{Prompt: "fixture", Images: []string{encoded, encoded}})
		require.NotNil(t, failure)
		require.Equal(t, http.StatusRequestEntityTooLarge, failure.Status)
		require.Contains(t, failure.Message, "50331648")
	})
	req, failure := ParseVideoRelayRequest("application/json", []byte(`{"model":"fixture","prompt":"plain","images":["YWJj"]}`))
	require.Nil(t, failure)
	require.Equal(t, 3, req.References.MaxImageBytes)
	settings := OpenAIVideoRelaySettings{Resolutions: []string{"720p"}, ReferenceLimits: &VideoRelayReferenceLimits{MaxImages: 1, MaxTotal: 1, AllowImageBase64: true, ImageBase64MaxBytes: 2, Base64TotalMaxBytes: 10, ReferenceResolutions: []string{"720p"}}}
	failure = ValidateVideoRelayReferences(req.References, settings, "720p")
	require.NotNil(t, failure)
	require.Equal(t, http.StatusRequestEntityTooLarge, failure.Status)
}

func TestVideoRelayReferenceArrayStopsAtGlobalCount(t *testing.T) {
	// Use ordinary bounded fixtures: all allowed entries are valid links.
	// The next element is a different JSON type; a decoder that reads this
	// element would report a format error rather than the early count error.
	for _, tc := range []struct {
		key, kind, chinese string
		limit              int
	}{
		{"images", "images", "图片", videoRelayMaxImages},
		{"videos", "videos", "视频", videoRelayMaxVideos},
		{"audios", "audio references", "音频", videoRelayMaxAudios},
	} {
		t.Run(tc.key, func(t *testing.T) {
			link := `"https://example.invalid/material"`
			prefix := `[` + strings.Repeat(link+",", tc.limit-1) + link
			valid := json.RawMessage(prefix + "]")
			values, failure := readVideoRelayReferenceArray(valid, tc.kind, tc.chinese, tc.limit, tc.key == "images")
			require.Nil(t, failure)
			require.Len(t, values, tc.limit)
			require.Equal(t, tc.limit, cap(values))
			overflow := json.RawMessage(prefix + `,{"not_a_string":true},` + strings.Repeat(link+",", 100) + link + "]")
			values, failure = readVideoRelayReferenceArray(overflow, tc.kind, tc.chinese, tc.limit, tc.key == "images")
			require.Nil(t, values)
			require.NotNil(t, failure)
			require.Equal(t, http.StatusBadRequest, failure.Status)
			require.Contains(t, failure.Message, "本次至少提供")
			require.Contains(t, failure.Message, tc.chinese)
			_, failure = ParseVideoRelayRequest("application/json", []byte(`{"model":"fixture","prompt":"plain","`+tc.key+`":`+string(overflow)+"}"))
			require.NotNil(t, failure)
			require.Contains(t, failure.Message, "本次至少提供")
		})
	}
	// Exact total of 50 remains valid and no reference list is truncated.
	all := map[string]any{"model": "fixture", "prompt": "plain"}
	for key, count := range map[string]int{"images": 30, "videos": 10, "audios": 10} {
		values := make([]string, count)
		for i := range values {
			values[i] = "https://example.invalid/material"
		}
		all[key] = values
	}
	body, err := json.Marshal(all)
	require.NoError(t, err)
	req, failure := ParseVideoRelayRequest("application/json", body)
	require.Nil(t, failure)
	require.Len(t, req.Images, 30)
	require.Len(t, req.Videos, 10)
	require.Len(t, req.Audios, 10)
}

func TestVideoRelayRequestRejectsUnknownFieldBeforeReadingValue(t *testing.T) {
	_, failure := ParseVideoRelayRequest("application/json", []byte(`{"model":"fixture","prompt":"text","unknown":{"value":"ordinary"},"seconds":5}`))
	require.NotNil(t, failure)
	require.Equal(t, http.StatusBadRequest, failure.Status)
	require.Contains(t, failure.Message, `"unknown"`)
	// The generic decoder is still used on small upstream replies. Only the
	// customer request rejects unsupported keys before decoding their values.
	_, err := decodeVideoRelayObjectFields([]byte(`{"unknown":`), validateVideoRelayRequestField)
	var rejected *VideoRelayError
	require.ErrorAs(t, err, &rejected)
	require.Contains(t, rejected.Message, `"unknown"`)
	object, err := decodeVideoRelayObject([]byte(`{"unknown":{"value":"ordinary"}}`))
	require.NoError(t, err)
	require.Contains(t, object, "unknown")
}
