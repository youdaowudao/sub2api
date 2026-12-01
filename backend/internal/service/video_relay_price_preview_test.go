//go:build unit && !red_old

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/stretchr/testify/require"
)

func videoPricingPreparedFixture(t *testing.T, req VideoPricingPreviewRequest) *PreparedVideoPricingPreview {
	t.Helper()
	p, err := PrepareVideoPricingPreview(req)
	require.NoError(t, err)
	return p
}

func videoPricingTable(groups string, rows ...string) []byte {
	return []byte(`{"success":true,"group_ratio":` + groups + `,"data":[` + strings.Join(rows, ",") + `]}`)
}

func videoPricingRow(model, mode string, quota int, price string, extra string) string {
	return fmt.Sprintf(`{"model_name":%q,"billing_mode":%q,"quota_type":%d,"model_price":%s,"enable_groups":["standard","premium"]%s}`, model, mode, quota, price, extra)
}

func videoPricingPreviewFixture(t *testing.T, req VideoPricingPreviewRequest, groups string, rows ...string) *VideoPricingPreviewResult {
	t.Helper()
	out, err := buildVideoPricingPreview(videoPricingPreparedFixture(t, req), videoPricingTable(groups, rows...), time.Unix(42, 0).UTC())
	require.NoError(t, err)
	return out
}

func videoPricingCost(resolution, unit string, minSec, maxSec int, price float64, reference bool) VideoRelayPriceRule {
	return VideoRelayPriceRule{Resolution: resolution, Unit: unit, MinSeconds: minSec, MaxSeconds: maxSec, Price: &price, HasReferenceVideo: reference}
}

func TestVideoPricingPreviewPrepareRejectsInvalidDraftAndBounds(t *testing.T) {
	cases := map[string]func(*VideoPricingPreviewRequest){
		"missing model":              func(r *VideoPricingPreviewRequest) { r.Models = nil },
		"duplicate model":            func(r *VideoPricingPreviewRequest) { r.Models = []string{"base", "base"} },
		"inexact model":              func(r *VideoPricingPreviewRequest) { r.Models = []string{"base-*"} },
		"factor scientific notation": func(r *VideoPricingPreviewRequest) { r.ConversionFactor = "1e2" },
		"factor zero":                func(r *VideoPricingPreviewRequest) { r.ConversionFactor = "0" },
		"factor omitted":             func(r *VideoPricingPreviewRequest) { r.ConversionFactor = "" },
		"factor length":              func(r *VideoPricingPreviewRequest) { r.ConversionFactor = strings.Repeat("9", 33) },
		"invalid proxy":              func(r *VideoPricingPreviewRequest) { n := int64(0); r.ProxyID = &n },
		"invalid duration":           func(r *VideoPricingPreviewRequest) { r.OpenAIVideos["default_seconds"] = 11 },
		"unrecognized draft field":   func(r *VideoPricingPreviewRequest) { r.OpenAIVideos["unrecognized"] = "unused" },
		"unselected override": func(r *VideoPricingPreviewRequest) {
			r.OpenAIVideos["model_overrides"] = map[string]any{"other": map[string]any{}}
		},
		"unrecognized override field": func(r *VideoPricingPreviewRequest) {
			r.OpenAIVideos["model_overrides"] = map[string]any{"base": map[string]any{"unrecognized": "unused"}}
		},
		"unrecognized price field": func(r *VideoPricingPreviewRequest) {
			r.OpenAIVideos["cost_rules"] = []any{map[string]any{"unknown": 1}}
		},
		"illegal final model": func(r *VideoPricingPreviewRequest) {
			r.OpenAIVideos["models_by_seconds"] = map[string]string{"5": "other-*"}
		},
		"invalid allowed seconds": func(r *VideoPricingPreviewRequest) { r.OpenAIVideos["allowed_seconds"] = []int{6, 10} },
		"invalid price rule": func(r *VideoPricingPreviewRequest) {
			r.OpenAIVideos["cost_rules"] = []VideoRelayPriceRule{videoPricingCost("720p", "per_item", 5, 10, -1, false)}
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			req := videoPricingFixture("base")
			mutate(&req)
			_, err := PrepareVideoPricingPreview(req)
			require.Equal(t, "VIDEO_PRICING_INVALID_DRAFT", infraerrors.Reason(err))
		})
	}
	req := videoPricingFixture("base")
	req.BaseURL = ""
	_, err := PrepareVideoPricingPreview(req)
	require.Equal(t, "VIDEO_PRICING_INVALID_URL", infraerrors.Reason(err))
	req.BaseURL = "https://localhost"
	_, err = PrepareVideoPricingPreview(req)
	require.Equal(t, "VIDEO_PRICING_PUBLIC_ONLY", infraerrors.Reason(err))
	req = videoPricingFixture()
	for i := range 500 {
		req.Models = append(req.Models, fmt.Sprintf("base-%d", i))
	}
	allowed := make([]int, 32)
	for i := range allowed {
		allowed[i] = i + 1
	}
	req.OpenAIVideos["allowed_seconds"] = allowed
	req.OpenAIVideos["resolutions"] = []string{"480p", "720p", "1080p"}
	_, err = PrepareVideoPricingPreview(req)
	require.Equal(t, "VIDEO_PRICING_PREVIEW_LIMIT", infraerrors.Reason(err))
	req.OpenAIVideos["resolutions"] = []string{"720p"}
	for i := range req.Models {
		req.Models[i] += strings.Repeat("x", 90)
	}
	p := videoPricingPreparedFixture(t, req)
	_, err = buildVideoPricingPreview(p, videoPricingTable(`{"standard":1}`), time.Now())
	require.Equal(t, "VIDEO_PRICING_PREVIEW_LIMIT", infraerrors.Reason(err))
}

type videoPricingFixtureTransport struct {
	do func(*http.Request, string, int64, int) (*http.Response, error)
}

func (f videoPricingFixtureTransport) Do(req *http.Request, proxy string, id int64, concurrency int) (*http.Response, error) {
	return f.do(req, proxy, id, concurrency)
}

func (f videoPricingFixtureTransport) DoWithTLS(*http.Request, string, int64, int, *tlsfingerprint.Profile) (*http.Response, error) {
	return nil, fmt.Errorf("unexpected provider transport")
}

type videoPricingFixtureBody struct {
	io.Reader
	closed bool
}

func (b *videoPricingFixtureBody) Close() error { b.closed = true; return nil }

func TestVideoPricingPreviewPublicRequestContract(t *testing.T) {
	for _, useProxy := range []bool{false, true} {
		t.Run(strconv.FormatBool(useProxy), func(t *testing.T) {
			req := videoPricingFixture("base")
			proxy := ""
			if useProxy {
				proxyID := int64(42)
				req.ProxyID = &proxyID
				proxy = "http://proxy.example.test:8080"
			}
			body := &videoPricingFixtureBody{Reader: strings.NewReader(string(videoPricingTable(`{"standard":1}`, videoPricingRow("base", "per_request", 1, "2", ""))))}
			calls := 0
			svc := &AccountTestService{cfg: &config.Config{}, httpUpstream: videoPricingFixtureTransport{do: func(r *http.Request, gotProxy string, accountID int64, concurrency int) (*http.Response, error) {
				calls++
				require.Equal(t, "https://pricing.example.test/deployment/api/pricing", r.URL.String())
				require.Equal(t, http.MethodGet, r.Method)
				require.Empty(t, r.Body)
				require.Equal(t, http.Header{"Accept": []string{"application/json"}}, r.Header)
				require.Equal(t, gotProxy, proxy)
				require.Zero(t, accountID)
				require.Zero(t, concurrency)
				require.Equal(t, HTTPUpstreamProfileDefault, HTTPUpstreamProfileFromContext(r.Context()))
				require.True(t, HTTPUpstreamRedirectsDisabled(r.Context()))
				require.True(t, HTTPUpstreamPublicHostsOnly(r.Context()))
				deadline, exists := r.Context().Deadline()
				require.True(t, exists)
				require.Positive(t, time.Until(deadline))
				require.LessOrEqual(t, time.Until(deadline), 10*time.Second)
				return &http.Response{StatusCode: 200, Body: body}, nil
			}}}
			p := videoPricingPreparedFixture(t, req)
			out, err := svc.PreviewVideoPricing(WithHTTPUpstreamProfile(context.Background(), HTTPUpstreamProfileOpenAI), p, proxy)
			require.NoError(t, err)
			require.Equal(t, 1, calls)
			require.True(t, body.closed)
			require.Len(t, out.Rows, 1)
			require.Equal(t, 4., *out.Rows[0].CostRules[0].Price)
			if useProxy {
				_, err = svc.PreviewVideoPricing(context.Background(), p, "")
				require.Equal(t, "VIDEO_PRICING_PROXY_UNAVAILABLE", infraerrors.Reason(err))
				require.Equal(t, 1, calls)
			}
		})
	}
}

func TestVideoPricingPreviewReadErrors(t *testing.T) {
	for _, tc := range []struct {
		name, body, reason string
		status             int
		transportErr       error
	}{
		{"no public price", `not public`, "VIDEO_PRICING_NOT_PUBLIC", 401, nil},
		{"forbidden", `not public`, "VIDEO_PRICING_NOT_PUBLIC", 403, nil},
		{"unavailable", `{}`, "VIDEO_PRICING_UNAVAILABLE", 503, nil},
		{"redirect response", `{}`, "VIDEO_PRICING_UNAVAILABLE", 302, nil},
		{"unexpected format", `[]`, "VIDEO_PRICING_UNKNOWN_FORMAT", 200, nil},
		{"unsupported response", `{"success":false}`, "VIDEO_PRICING_UNKNOWN_FORMAT", 200, nil},
		{"bounded read", strings.Repeat(" ", videoRelayResponseLimit+1), "VIDEO_PRICING_TOO_LARGE", 200, nil},
		{"timeout", "", "VIDEO_PRICING_UNAVAILABLE", 0, context.DeadlineExceeded},
		{"nonpublic destination feedback", "", "VIDEO_PRICING_PUBLIC_ONLY", 0, fmt.Errorf("resolved ip 127.0.0.1 is not allowed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			body := &videoPricingFixtureBody{Reader: strings.NewReader(tc.body)}
			svc := &AccountTestService{cfg: &config.Config{}, httpUpstream: videoPricingFixtureTransport{do: func(*http.Request, string, int64, int) (*http.Response, error) {
				calls++
				if tc.transportErr != nil {
					return nil, tc.transportErr
				}
				return &http.Response{StatusCode: tc.status, Body: body}, nil
			}}}
			p := videoPricingPreparedFixture(t, videoPricingFixture("base"))
			_, err := svc.PreviewVideoPricing(context.Background(), p, "")
			require.Equal(t, tc.reason, infraerrors.Reason(err))
			require.Equal(t, 1, calls)
			if tc.transportErr == nil {
				require.True(t, body.closed)
			}
		})
	}
}

func TestVideoPricingPreviewScalarAndGroupClassification(t *testing.T) {
	req := videoPricingFixture("base", "other", "unknown")
	rows := []string{videoPricingRow("base", "per_request", 1, "1.25", ""), videoPricingRow("other", "per_second", 1, "0.5", "")}
	out := videoPricingPreviewFixture(t, req, `{"premium":1.5,"standard":1}`, rows...)
	require.Equal(t, "group_selection_required", out.Reason)
	require.Equal(t, []string{"premium", "standard"}, out.UpstreamGroups)
	require.Empty(t, out.Rows[0].CostRules)
	req.UpstreamGroup = "premium"
	out = videoPricingPreviewFixture(t, req, `{"premium":1.5,"standard":1}`, rows...)
	require.Equal(t, "premium", out.UpstreamGroup)
	require.Equal(t, "1.5", out.GroupRatio)
	require.Equal(t, "2", out.ConversionFactor)
	require.Equal(t, "per_item", out.Rows[0].CostRules[0].Unit)
	require.Equal(t, 3.75, *out.Rows[0].CostRules[0].Price)
	require.Equal(t, "1.25", out.Rows[0].Segments[0].UpstreamPrice)
	require.Equal(t, "per_second", out.Rows[1].CostRules[0].Unit)
	require.Equal(t, 1.5, *out.Rows[1].CostRules[0].Price)
	require.Equal(t, "model_missing", out.Rows[2].Segments[0].Reason)
	require.Nil(t, out.Rows[2].CostRules)
	req.UpstreamGroup = ""
	out = videoPricingPreviewFixture(t, req, `{"premium":1.5,"unknown":null}`, rows...)
	require.Equal(t, "group_selection_required", out.Reason, "invalid group must not silently make the only valid group authoritative")
	out = videoPricingPreviewFixture(t, req, `{"premium":0}`, rows...)
	require.Equal(t, "group_invalid", out.Reason)
	out = videoPricingPreviewFixture(t, req, `{"standard":1}`, rows[0], rows[0], rows[1])
	require.Equal(t, "standard", out.UpstreamGroup)
	require.Equal(t, "model_duplicate", out.Rows[0].Segments[0].Reason)
	require.Nil(t, out.Rows[0].CostRules)
	require.NotEmpty(t, out.Rows[1].CostRules)
}

func TestVideoPricingPreviewVideoMultiModes(t *testing.T) {
	cases := []struct {
		name, pricing, reason, unit string
		want                        float64
	}{
		{"seconds table priority", `{"output_per_second":99,"resolution_per_second":{"720p":0.25}}`, "", "per_second", .5},
		{"seconds scalar", `{"output_per_second":0.25,"ref_video_per_second":0.1}`, "", "per_second", .5},
		{"per item table priority", `{"output_per_second":0,"per_request":99,"resolution_per_request":{"720p":0.5}}`, "", "per_item", 1},
		{"per item scalar", `{"output_per_second":0,"per_request":0.5}`, "", "per_item", 1},
		{"missing resolution", `{"output_per_second":99,"resolution_per_second":{"480p":0.25}}`, "resolution_missing", "", 0},
		{"unusable competing table", `{"resolution_per_second":{"720p":0},"per_request":1}`, "invalid_price", "", 0},
		{"mixed modes", `{"output_per_second":0.25,"per_request":1}`, "unsupported_pricing", "", 0},
		{"token modes", `{"output_per_second":0,"token_per_million":0.5}`, "unsupported_pricing", "", 0},
		{"unknown pricing field", `{"output_per_second":0.25,"parameter_formula":"unknown"}`, "unsupported_pricing", "", 0},
		{"zero placeholder", `{"output_per_second":0}`, "invalid_price", "", 0},
		{"duplicate normalized resolution", `{"output_per_second":0,"resolution_per_second":{"720p":0.25,"hd":0.25}}`, "invalid_price", "", 0},
		{"negative amount", `{"output_per_second":-0.25}`, "invalid_price", "", 0},
		{"wrong type", `{"output_per_second":"0.25"}`, "invalid_price", "", 0},
		{"excess exponent", `{"output_per_second":1e1000000}`, "invalid_price", "", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := videoPricingPreviewFixture(t, videoPricingFixture("base"), `{"standard":1}`, videoPricingRow("base", "video_multi", 1, "99", `,"video_pricing":`+tc.pricing))
			row := out.Rows[0]
			require.Equal(t, tc.reason, row.Segments[0].Reason)
			if tc.reason != "" {
				require.Nil(t, row.CostRules)
			} else {
				require.Len(t, row.CostRules, 1)
				require.Equal(t, tc.unit, row.CostRules[0].Unit)
				require.Equal(t, tc.want, *row.CostRules[0].Price)
			}
		})
	}
	for _, mode := range []string{"per_second", "per_request", "video_multi"} {
		for _, quota := range []string{"", `,"quota_type":2`} {
			t.Run(mode+quota, func(t *testing.T) {
				other := ""
				if mode == "video_multi" {
					other = `,"video_pricing":{"output_per_second":2}`
				}
				row := fmt.Sprintf(`{"model_name":"base","billing_mode":%q,"model_price":5,"enable_groups":["standard"]%s%s}`, mode, other, quota)
				out := videoPricingPreviewFixture(t, videoPricingFixture("base"), `{"standard":1}`, row)
				require.Equal(t, "unsupported_pricing", out.Rows[0].Segments[0].Reason)
				require.Nil(t, out.Rows[0].CostRules)
			})
		}
	}
	out := videoPricingPreviewFixture(t, videoPricingFixture("base"), `{"standard":1}`, `{"model_name":"base","billing_mode":"per_request","quota_type":1,"model_price":2,"enable_groups":["another"]}`)
	require.Equal(t, "group_not_enabled", out.Rows[0].Segments[0].Reason)
}

func TestVideoPricingPreviewReferenceQuote(t *testing.T) {
	const groups = `{"standard":1.5}`
	row := func(name, pricing string) string {
		return videoPricingRow(name, "video_multi", 1, "99", `,"video_pricing":`+pricing)
	}
	readWire := func(t *testing.T, result *VideoPricingPreviewResult) (string, bool) {
		t.Helper()
		wire, err := json.Marshal(result)
		require.NoError(t, err)
		var fields map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(wire, &fields))
		price, exists := fields["upstream_reference_video_prices"]
		return string(price), exists
	}

	t.Run("final model and resolution", func(t *testing.T) {
		req := videoPricingFixture("base")
		req.OpenAIVideos["max_seconds"] = 12
		req.OpenAIVideos["resolutions"] = []string{"480p", "720p"}
		req.OpenAIVideos["models_by_seconds"] = map[string]string{"10": "special"}
		basic := row("base", `{"per_request":1}`)
		special := row("special", `{"output_per_second":1,"per_request":1}`)
		old := videoPricingPreviewFixture(t, req, groups, basic, special)
		result := videoPricingPreviewFixture(t, req, groups,
			row("base", `{"per_request":1,"ref_video_per_second":99,"resolution_ref_video_per_second":{"480p":0,"hd":1.5e-1}}`),
			row("special", `{"output_per_second":1,"per_request":1,"ref_video_per_second":0.2}`))
		require.Equal(t, old.Rows, result.Rows)
		require.Len(t, result.Rows[0].Segments, 6)
		require.Equal(t, "unsupported_pricing", result.Rows[0].Segments[1].Reason)
		price, exists := readWire(t, result)
		require.True(t, exists)
		require.JSONEq(t, `{"base":{"480p":"0","720p":"0.15"},"special":{"480p":"0.2","720p":"0.2"}}`, price)
	})

	t.Run("missing or invalid", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			rows []string
		}{
			{"missing model", nil},
			{"old mode", []string{videoPricingRow("base", "per_request", 1, "2", "")}},
			{"output tier and token rate", []string{row("base", `{"per_request":1,"with_ref_video_per_second":0.3,"with_ref_video_token_per_million":80}`)}},
			{"missing resolution", []string{row("base", `{"per_request":1,"ref_video_per_second":0.5,"resolution_ref_video_per_second":{"480p":0.2}}`)}},
			{"null table overrides scalar", []string{row("base", `{"per_request":1,"ref_video_per_second":0.5,"resolution_ref_video_per_second":null}`)}},
			{"conflicting table aliases", []string{row("base", `{"per_request":1,"resolution_ref_video_per_second":{"720p":0,"hd":0.2}}`)}},
			{"invalid resolution", []string{row("base", `{"per_request":1,"resolution_ref_video_per_second":{"720p":0.1,"unknown":0.2}}`)}},
			{"invalid scalar", []string{row("base", `{"per_request":1,"ref_video_per_second":"0"}`)}},
			{"invalid amount", []string{row("base", `{"per_request":1,"ref_video_per_second":-0.01}`)}},
			{"unknown structure", []string{row("base", `{"per_request":1,"ref_video_per_second":0.02,"unknown_formula":0}`)}},
			{"duplicate model", []string{row("base", `{"per_request":1,"ref_video_per_second":0.02}`), row("base", `{"per_request":1}`)}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				result := videoPricingPreviewFixture(t, videoPricingFixture("base"), groups, tc.rows...)
				price, exists := readWire(t, result)
				require.True(t, exists)
				require.JSONEq(t, `{}`, price)
			})
		}
	})

	t.Run("optional quotes cannot invalidate a usable cost preview", func(t *testing.T) {
		prepared := videoPricingPreparedFixture(t, videoPricingFixture("base"))
		body := videoPricingTable(groups, row("base", `{"per_request":1,"ref_video_per_second":0}`))
		fetched := time.Unix(42, 0).UTC()

		// Pad the prepared fixture to exercise the serialized size boundary precisely.
		prepared.rows[0].spec.ReferenceFormat = "x"
		regular, err := buildVideoPricingPreview(prepared, body, fetched)
		require.NoError(t, err)
		price, exists := readWire(t, regular)
		require.True(t, exists)
		require.JSONEq(t, `{"base":{"720p":"0"}}`, price)
		regular.UpstreamReferenceVideoPrices = nil
		original, err := json.Marshal(regular)
		require.NoError(t, err)
		atLimit := videoPricingPreviewMaxOutput - len(original) + 1
		prepared.rows[0].spec.ReferenceFormat = strings.Repeat("x", atLimit)
		result, err := buildVideoPricingPreview(prepared, body, fetched)
		require.NoError(t, err)
		_, exists = readWire(t, result)
		require.False(t, exists)
		require.Equal(t, regular.Rows[0].CostRules, result.Rows[0].CostRules)
		wire, err := json.Marshal(result)
		require.NoError(t, err)
		require.Len(t, wire, videoPricingPreviewMaxOutput)

		prepared.rows[0].spec.ReferenceFormat += "x"
		_, err = buildVideoPricingPreview(prepared, body, fetched)
		require.Equal(t, "VIDEO_PRICING_PREVIEW_LIMIT", infraerrors.Reason(err))
	})
}

func TestVideoPricingPreviewFinalMappingRanges(t *testing.T) {
	req := videoPricingFixture("base")
	req.OpenAIVideos["max_seconds"] = math.MaxInt32
	req.OpenAIVideos["resolutions"] = []string{"4k"}
	req.OpenAIVideos["models_by_seconds"] = map[string]string{"10": "Ten"}
	out := videoPricingPreviewFixture(t, req, `{"standard":1}`, videoPricingRow("base", "per_request", 1, "2", ""), videoPricingRow("Ten", "per_request", 1, "3", ""), videoPricingRow("ten", "per_request", 1, "9", ""))
	rules := out.Rows[0].CostRules
	require.Equal(t, []VideoRelayPriceRule{
		videoPricingCost("2160p", "per_item", 5, 9, 4, false), videoPricingCost("2160p", "per_item", 10, 10, 6, false), videoPricingCost("2160p", "per_item", 11, math.MaxInt32, 4, false),
	}, rules)
	require.Len(t, out.Rows[0].Segments, 3)
	require.Equal(t, "Ten", out.Rows[0].Segments[1].FinalModel)
	require.Equal(t, "6", strconv.FormatFloat(*out.Rows[0].Segments[1].Price, 'f', -1, 64))
	out = videoPricingPreviewFixture(t, req, `{"standard":1}`, videoPricingRow("base", "per_second", 1, "1e50", ""))
	require.Equal(t, "price_limit", out.Rows[0].Segments[0].Reason)
	require.Nil(t, out.Rows[0].CostRules)
}

func TestVideoPricingPreviewCostMerge(t *testing.T) {
	oldWide := videoPricingCost("720p", "per_item", 1, math.MaxInt32, 7, false)
	oldRef := videoPricingCost("720p", "per_item", 1, 30, 9, true)
	oldWildcard := videoPricingCost("", "per_item", 1, 30, 0, false)
	oldOther := videoPricingCost("1080p", "per_item", 1, 30, 9, false)
	req := videoPricingFixture("base", "unchanged")
	req.ConversionFactor = "1"
	req.OpenAIVideos["allowed_seconds"] = []int{5, 10}
	req.OpenAIVideos["cost_rules"] = []VideoRelayPriceRule{oldWide, oldRef, oldWildcard, oldOther}
	req.OpenAIVideos["model_overrides"] = map[string]any{
		"base":      map[string]any{"models_by_seconds": map[string]string{"10": "long"}},
		"unchanged": map[string]any{"cost_rules": []VideoRelayPriceRule{}},
	}
	before, err := json.Marshal(req.OpenAIVideos)
	require.NoError(t, err)
	out := videoPricingPreviewFixture(t, req, `{"standard":1}`, videoPricingRow("base", "per_request", 1, "2", ""), videoPricingRow("long", "per_request", 1, "2", ""))
	r := out.Rows[0]
	require.True(t, r.CostInherited)
	require.Equal(t, []VideoRelayPriceRule{oldWide}, r.RemovedCostRules)
	require.Equal(t, []VideoRelayPriceRule{oldRef, oldWildcard, oldOther, videoPricingCost("720p", "per_item", 5, 10, 2, false)}, r.CostRules)
	require.Equal(t, oldWide, *r.Segments[0].OldRule)
	require.False(t, out.Rows[1].CostInherited)
	require.NotNil(t, out.Rows[1].OldCostRules)
	require.Empty(t, out.Rows[1].OldCostRules)
	require.Nil(t, out.Rows[1].CostRules)
	after, err := json.Marshal(req.OpenAIVideos)
	require.NoError(t, err)
	require.JSONEq(t, string(before), string(after))

	// Partial knowledge must preserve every overlapping old ordinary interval.
	out = videoPricingPreviewFixture(t, req, `{"standard":1}`, videoPricingRow("base", "per_request", 1, "2", ""))
	r = out.Rows[0]
	require.Equal(t, "conflict", r.Segments[0].Reason)
	require.Equal(t, "model_missing", r.Segments[1].Reason)
	require.Nil(t, r.CostRules)
	require.Empty(t, r.RemovedCostRules)

	// Known prices with equal effective value leave inherited rules alone.
	out = videoPricingPreviewFixture(t, req, `{"standard":1}`, videoPricingRow("base", "per_request", 1, "7", ""), videoPricingRow("long", "per_request", 1, "7", ""))
	require.Equal(t, "unchanged", out.Rows[0].Reason)
	require.Nil(t, out.Rows[0].CostRules)

	// Unproven intervals do not clear inherited wildcard or reference prices.
	req.OpenAIVideos["cost_rules"] = []VideoRelayPriceRule{oldWildcard, oldRef}
	out = videoPricingPreviewFixture(t, req, `{"standard":1}`, videoPricingRow("base", "per_request", 1, "2", ""))
	require.Equal(t, []VideoRelayPriceRule{oldWildcard, oldRef, videoPricingCost("720p", "per_item", 5, 5, 2, false)}, out.Rows[0].CostRules)

	// Existing rule in a non-orderable gap is never removed or overlapped.
	gap := videoPricingCost("720p", "per_item", 6, 9, 8, false)
	req.OpenAIVideos["cost_rules"] = []VideoRelayPriceRule{gap}
	out = videoPricingPreviewFixture(t, req, `{"standard":1}`, videoPricingRow("base", "per_request", 1, "2", ""), videoPricingRow("long", "per_request", 1, "2", ""))
	require.Equal(t, []VideoRelayPriceRule{gap, videoPricingCost("720p", "per_item", 5, 5, 2, false), videoPricingCost("720p", "per_item", 10, 10, 2, false)}, out.Rows[0].CostRules)
	require.Empty(t, out.Rows[0].RemovedCostRules)
}

func TestVideoPricingPreviewDiscreteFullCoverageAndRuleLimits(t *testing.T) {
	req := videoPricingFixture("base", "other")
	req.ConversionFactor = "1"
	allowed := make([]int, 32)
	models := map[string]string{}
	rows := []string{videoPricingRow("other", "per_request", 1, "2", "")}
	for i := range allowed {
		seconds := 2 + 2*i
		allowed[i] = seconds
		name := fmt.Sprintf("final-%d", i)
		models[strconv.Itoa(seconds)] = name
		rows = append(rows, videoPricingRow(name, "per_request", 1, "2", ""))
	}
	req.OpenAIVideos["allowed_seconds"] = allowed
	req.OpenAIVideos["default_seconds"] = 2
	req.OpenAIVideos["resolutions"] = []string{"480p", "720p", "1080p"}
	req.OpenAIVideos["model_overrides"] = map[string]any{"base": map[string]any{"models_by_seconds": models}}
	out := videoPricingPreviewFixture(t, req, `{"standard":1}`, rows...)
	require.Len(t, out.Rows[0].Segments, 96)
	require.Len(t, out.Rows[0].CostRules, 3)
	for _, rule := range out.Rows[0].CostRules {
		require.Equal(t, 2, rule.MinSeconds)
		require.Equal(t, 64, rule.MaxSeconds)
	}
	for i := range allowed {
		rows[i+1] = videoPricingRow(fmt.Sprintf("final-%d", i), "per_request", 1, strconv.Itoa(1+i%2), "")
	}
	out = videoPricingPreviewFixture(t, req, `{"standard":1}`, rows...)
	require.Equal(t, "rules_limit", out.Rows[0].Reason)
	require.Nil(t, out.Rows[0].CostRules)
	require.Len(t, out.Rows[1].CostRules, 3, "another model still receives its valid candidates")
}
