package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/util/urlvalidator"
	"github.com/shopspring/decimal"
)

const (
	videoPricingPreviewMaxModels = 500
	videoPricingPreviewMaxCells  = 32000
	videoPricingPreviewMaxOutput = 2 << 20
)

// VideoPricingPreviewRequest is a transient, credential-free account draft.
// The management form supplies the actual selected saved-mapping rows; this
// service validates the supplied draft, not membership in a persisted account.
type VideoPricingPreviewRequest struct {
	BaseURL          string         `json:"base_url"`
	ProxyID          *int64         `json:"proxy_id"`
	OpenAIVideos     map[string]any `json:"openai_videos"`
	Models           []string       `json:"models"`
	ConversionFactor string         `json:"conversion_factor"`
	UpstreamGroup    string         `json:"upstream_group"`
}

type videoPricingPreparedRow struct {
	model         string
	spec          OpenAIVideoRelaySettings
	costs         []VideoRelayPriceRule
	costInherited bool
	segments      []videoRelaySecondsRange
}

// PreparedVideoPricingPreview separates the complete local draft validation
// from the optional proxy lookup and the single public pricing request.
type PreparedVideoPricingPreview struct {
	baseURL string
	proxyID *int64
	factor  decimal.Decimal
	group   string
	rows    []videoPricingPreparedRow
}

type VideoPricingPreviewResult struct {
	UpstreamGroups               []string                      `json:"upstream_groups"`
	UpstreamGroup                string                        `json:"upstream_group,omitempty"`
	GroupRatio                   string                        `json:"group_ratio,omitempty"`
	ConversionFactor             string                        `json:"conversion_factor"`
	FetchedAt                    time.Time                     `json:"fetched_at"`
	Reason                       string                        `json:"reason,omitempty"`
	Rows                         []VideoPricingPreviewRow      `json:"rows"`
	UpstreamReferenceVideoPrices *map[string]map[string]string `json:"upstream_reference_video_prices,omitempty"`
}

type VideoPricingPreviewRow struct {
	Model            string                       `json:"model"`
	Spec             OpenAIVideoRelaySettings     `json:"spec"`
	OldCostRules     []VideoRelayPriceRule        `json:"old_cost_rules"`
	CostInherited    bool                         `json:"cost_inherited"`
	Segments         []VideoPricingPreviewSegment `json:"segments"`
	RemovedCostRules []VideoRelayPriceRule        `json:"removed_cost_rules,omitempty"`
	CostRules        []VideoRelayPriceRule        `json:"cost_rules,omitempty"`
	Reason           string                       `json:"reason,omitempty"`
}

type VideoPricingPreviewSegment struct {
	Resolution    string               `json:"resolution"`
	MinSeconds    int                  `json:"min_seconds"`
	MaxSeconds    int                  `json:"max_seconds"`
	FinalModel    string               `json:"final_model"`
	Unit          string               `json:"unit,omitempty"`
	UpstreamPrice string               `json:"upstream_price,omitempty"`
	Price         *float64             `json:"price,omitempty"`
	OldRule       *VideoRelayPriceRule `json:"old_rule,omitempty"`
	Reason        string               `json:"reason,omitempty"`
}

var videoPricingFactorPattern = regexp.MustCompile(`^(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)$`)

func videoPricingInvalidDraft(model string) error {
	err := infraerrors.BadRequest("VIDEO_PRICING_INVALID_DRAFT", "The video pricing draft is invalid. Correct the selected model's settings before previewing. No costs were changed.")
	if model != "" {
		return err.WithMetadata(map[string]string{"model": model})
	}
	return err
}

func videoPricingPreviewLimit() error {
	return infraerrors.New(http.StatusRequestEntityTooLarge, "VIDEO_PRICING_PREVIEW_LIMIT", "The pricing preview is too large. Select fewer models or fill in the costs manually. No costs were changed.")
}

func videoPricingInvalidURL() error {
	return infraerrors.BadRequest("VIDEO_PRICING_INVALID_URL", "The upstream address is invalid or not allowed by the current upstream settings. Correct the address or fill in the costs manually. No costs were changed.")
}

func videoPricingPublicOnly() error {
	return infraerrors.BadRequest("VIDEO_PRICING_PUBLIC_ONLY", "This preview can only read public upstream pricing. Fill in the costs manually for private upstreams. No costs were changed.")
}

func videoPricingUnavailable() error {
	return infraerrors.New(http.StatusBadGateway, "VIDEO_PRICING_UNAVAILABLE", "Could not read the public pricing table. Retry the preview or fill in the costs manually. No costs were changed.")
}

func videoPricingUnknownFormat() error {
	return infraerrors.New(http.StatusBadGateway, "VIDEO_PRICING_UNKNOWN_FORMAT", "The public pricing table format is not recognized. Fill in the costs manually. No costs were changed.")
}

func videoPricingExactModel(model string) bool {
	return model != "" && strings.TrimSpace(model) == model && utf8.ValidString(model) && utf8.RuneCountInString(model) <= 100 &&
		!strings.ContainsAny(model, "*?") && !strings.ContainsFunc(model, unicode.IsControl)
}

// Admit only the documented account fields in the preview draft. Ordinary
// account-save parsing remains unchanged (including its existing limits).
func videoPricingAllowedRow(row map[string]any, defaults bool) bool {
	for key, value := range row {
		if defaults && key == "model_overrides" {
			continue
		}
		if !slices.Contains(videoRelaySpecKeys, key) && !slices.Contains(videoRelayMetadataKeys, key) {
			return false
		}
		if key == "cost_rules" {
			// Validate the nested rule shape as well, before the existing
			// price normalization supplies all business validation.
			if value == nil || validateVideoRelayCollectionLimit(value, key, 64) != nil {
				return false
			}
			payload, err := json.Marshal(value)
			if err != nil {
				return false
			}
			var rules []map[string]json.RawMessage
			if err := json.Unmarshal(payload, &rules); err != nil || rules == nil {
				return false
			}
			for _, rule := range rules {
				if rule == nil {
					return false
				}
				for field := range rule {
					switch field {
					case "resolution", "min_seconds", "max_seconds", "unit", "price", "has_reference_video", "reference_billing_mode", "reference_price":
					default:
						return false
					}
				}
			}
		}
	}
	return true
}

func PrepareVideoPricingPreview(req VideoPricingPreviewRequest) (*PreparedVideoPricingPreview, error) {
	base := strings.TrimSpace(req.BaseURL)
	// The pure phase rejects malformed addresses before any proxy lookup;
	// deployment URL policy is checked separately by AccountTestService.
	if _, err := urlvalidator.ValidateURLFormat(base, true); err != nil {
		return nil, videoPricingInvalidURL()
	}
	collection, err := canonicalVideoRelayCollectionURL(base)
	if err != nil {
		return nil, videoPricingInvalidURL()
	}
	if urlvalidator.IsBlockedHost(collection.Hostname()) {
		return nil, videoPricingPublicOnly()
	}
	if req.ProxyID != nil && *req.ProxyID <= 0 {
		return nil, videoPricingInvalidDraft("")
	}
	if len(req.ConversionFactor) > 32 || !videoPricingFactorPattern.MatchString(req.ConversionFactor) {
		return nil, videoPricingInvalidDraft("")
	}
	factor, err := decimal.NewFromString(req.ConversionFactor)
	if err != nil || !factor.IsPositive() {
		return nil, videoPricingInvalidDraft("")
	}
	if len(req.Models) == 0 || len(req.Models) > videoPricingPreviewMaxModels || req.OpenAIVideos == nil || !videoPricingAllowedRow(req.OpenAIVideos, true) {
		return nil, videoPricingInvalidDraft("")
	}
	selected := make(map[string]bool, len(req.Models))
	for _, model := range req.Models {
		if !videoPricingExactModel(model) || selected[model] {
			return nil, videoPricingInvalidDraft("")
		}
		selected[model] = true
	}
	if value, exists := req.OpenAIVideos["model_overrides"]; exists {
		overrides, ok := videoRelayObject(value)
		if !ok || len(overrides) > videoPricingPreviewMaxModels {
			return nil, videoPricingInvalidDraft("")
		}
		for model, value := range overrides {
			if !selected[model] {
				return nil, videoPricingInvalidDraft("")
			}
			row, ok := videoRelayObject(value)
			if !ok || !videoPricingAllowedRow(row, false) {
				return nil, videoPricingInvalidDraft(model)
			}
		}
	}
	creds := map[string]any{
		"base_url": base, "openai_capabilities": []string{"videos"},
		OpenAIVideoRelayCredentialsKey: req.OpenAIVideos,
	}
	if err := normalizeVideoRelayCredentialsDraft(PlatformOpenAI, AccountTypeAPIKey, creds, nil, true); err != nil {
		// Existing normalization includes the failing selected model, where
		// known, and uses fixed validation descriptions rather than values.
		return nil, infraerrors.BadRequest("VIDEO_PRICING_INVALID_DRAFT", infraerrors.Message(err)+" No costs were changed.")
	}
	account := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: creds}
	raw, ok := videoRelayObject(creds[OpenAIVideoRelayCredentialsKey])
	if !ok {
		return nil, videoPricingInvalidDraft("")
	}
	prepared := &PreparedVideoPricingPreview{baseURL: base, proxyID: req.ProxyID, factor: factor, group: req.UpstreamGroup,
		rows: make([]videoPricingPreparedRow, 0, len(req.Models))}
	remaining := videoPricingPreviewMaxCells
	for _, model := range req.Models {
		spec, valid := account.VideoRelaySettingsForModel(model)
		if !valid {
			return nil, videoPricingInvalidDraft(model)
		}
		for _, final := range spec.ModelsBySeconds {
			if !videoPricingExactModel(final) {
				return nil, videoPricingInvalidDraft(model)
			}
		}
		costs, err := account.videoRelayCostRules(model)
		override, ok := videoRelayOverride(raw, model)
		if err != nil || !ok {
			return nil, videoPricingInvalidDraft(model)
		}
		_, explicit := override["cost_rules"]
		segments := videoRelaySegments(spec, nil, costs)
		if len(segments) == 0 || len(spec.Resolutions) > remaining/len(segments) {
			return nil, videoPricingPreviewLimit()
		}
		remaining -= len(spec.Resolutions) * len(segments)
		prepared.rows = append(prepared.rows, videoPricingPreparedRow{model: model, spec: spec, costs: costs, costInherited: !explicit, segments: segments})
	}
	return prepared, nil
}

// PreviewVideoPricing only reads the public price table. It does not retrieve
// any saved account, use account credentials, or change the ordinary video
// forwarding profile, cost snapshots, or persistent account settings.
func (s *AccountTestService) PreviewVideoPricing(ctx context.Context, prepared *PreparedVideoPricingPreview, proxyURL string) (*VideoPricingPreviewResult, error) {
	if prepared == nil || s == nil || s.httpUpstream == nil {
		return nil, videoPricingUnavailable()
	}
	if prepared.proxyID != nil && proxyURL == "" {
		return nil, infraerrors.BadRequest("VIDEO_PRICING_PROXY_UNAVAILABLE", "The selected proxy is unavailable. Choose an available proxy or fill in the costs manually. No costs were changed.")
	}
	base, err := s.validateUpstreamBaseURL(prepared.baseURL)
	if err != nil {
		return nil, videoPricingInvalidURL()
	}
	collection, err := canonicalVideoRelayCollectionURL(base)
	if err != nil {
		return nil, videoPricingInvalidURL()
	}
	target := strings.TrimSuffix(collection.String(), videoRelayCollectionPath) + "/api/pricing"
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// Explicit Default also prevents callers from carrying a provider profile
	// into the public metadata request. The existing profile helper treats
	// Default as a no-op, so override the context value here.
	ctx = context.WithValue(ctx, httpUpstreamProfileContextKey{}, HTTPUpstreamProfileDefault)
	ctx = WithHTTPUpstreamPublicHostsOnly(WithHTTPUpstreamRedirectsDisabled(ctx))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, videoPricingInvalidURL()
	}
	req.Header.Set("Accept", "application/json")
	if ctx.Err() != nil {
		return nil, videoPricingUnavailable()
	}
	resp, err := s.httpUpstream.Do(req, proxyURL, 0, 0)
	if err != nil {
		// Existing host validator reports forbidden resolved addresses as a
		// distinct error. Never expose the address or upstream error itself.
		if strings.HasPrefix(err.Error(), "resolved ip ") && strings.HasSuffix(err.Error(), " is not allowed") {
			return nil, videoPricingPublicOnly()
		}
		return nil, videoPricingUnavailable()
	}
	if resp == nil || resp.Body == nil {
		return nil, videoPricingUnavailable()
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, infraerrors.New(http.StatusBadGateway, "VIDEO_PRICING_NOT_PUBLIC", "The upstream pricing table is not publicly readable. Fill in the costs manually. No costs were changed.")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, videoPricingUnavailable()
	}
	body, err := readVideoRelayBody(resp.Body, videoRelayResponseLimit)
	if errors.Is(err, errVideoRelayBodyTooLarge) {
		return nil, infraerrors.New(http.StatusBadGateway, "VIDEO_PRICING_TOO_LARGE", "The public pricing table is too large. Fill in the costs manually. No costs were changed.")
	}
	if err != nil || ctx.Err() != nil {
		return nil, videoPricingUnavailable()
	}
	result, err := buildVideoPricingPreview(prepared, body, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, videoPricingUnavailable()
	}
	return result, nil
}

// Preserve exact decimal inputs where possible, while bounding the textual
// precision and exponent before constructing a decimal from upstream JSON.
func videoPricingNumber(raw json.RawMessage) (decimal.Decimal, bool) {
	value := string(bytes.TrimSpace(raw))
	if len(value) == 0 || len(value) > 128 || value[0] == '"' || !json.Valid([]byte(value)) {
		return decimal.Zero, false
	}
	if index := strings.IndexAny(value, "eE"); index >= 0 {
		exponent, err := strconv.Atoi(value[index+1:])
		if err != nil || exponent < -308 || exponent > 308 {
			return decimal.Zero, false
		}
	}
	f, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsInf(f, 0) || math.IsNaN(f) || f < 0 {
		return decimal.Zero, false
	}
	n, err := decimal.NewFromString(value)
	return n, err == nil && !n.IsNegative() && (f != 0 || n.IsZero())
}

type videoPricingMode struct {
	unit       string
	scalar     decimal.Decimal
	hasScalar  bool
	byRes      map[string]decimal.Decimal
	invalidRes map[string]bool
	positive   bool
	malformed  bool
}

func readVideoPricingMode(object map[string]json.RawMessage, unit, scalarKey, tableKey string, allowZero bool) videoPricingMode {
	mode := videoPricingMode{unit: unit}
	if table, exists := object[tableKey]; exists {
		mode.byRes = make(map[string]decimal.Decimal)
		mode.invalidRes = make(map[string]bool)
		values, err := decodeVideoRelayObject(table)
		if err != nil {
			mode.malformed = true
			return mode
		}
		for name, raw := range values {
			resolution, valid := NormalizeVideoRelayResolution(name)
			if _, exists := mode.byRes[resolution]; exists || !valid || mode.invalidRes[resolution] {
				mode.malformed = true
				return mode
			}
			n, valid := videoPricingNumber(raw)
			if !valid || (!allowZero && !n.IsPositive()) {
				mode.invalidRes[resolution] = true
				continue
			}
			mode.byRes[resolution] = n
			mode.positive = mode.positive || n.IsPositive()
		}
		return mode
	}
	if raw, exists := object[scalarKey]; exists {
		n, valid := videoPricingNumber(raw)
		mode.scalar = n
		mode.malformed = !valid
		mode.positive = valid && n.IsPositive()
		mode.hasScalar = valid && (allowZero || mode.positive)
	}
	return mode
}

func (mode videoPricingMode) quote(resolution string) (decimal.Decimal, string) {
	if mode.byRes != nil {
		if mode.invalidRes[resolution] {
			return decimal.Zero, "invalid_price"
		}
		value, found := mode.byRes[resolution]
		if !found {
			return decimal.Zero, "resolution_missing"
		}
		return value, ""
	}
	if !mode.hasScalar {
		return decimal.Zero, "invalid_price"
	}
	return mode.scalar, ""
}

type videoPricingQuotedModel struct {
	mode      videoPricingMode
	reference videoPricingMode
	reason    string
}

func classifyVideoPricingModel(object map[string]json.RawMessage, group string) videoPricingQuotedModel {
	// Unknown pricing structures are not guessed. The other known fields in
	// the public catalog format are descriptive/legacy catalog metadata; they
	// are not used when the explicit quota type and billing mode agree.
	for key := range object {
		switch key {
		case "model_name", "billing_mode", "quota_type", "model_price", "video_pricing", "enable_groups",
			"completion_ratio", "model_ratio", "owner_by", "supported_endpoint_types", "vendor_id", "description", "icon":
		default:
			return videoPricingQuotedModel{reason: "unsupported_pricing"}
		}
	}
	var quota int
	var billingMode string
	if json.Unmarshal(object["quota_type"], &quota) != nil || quota != 1 || json.Unmarshal(object["billing_mode"], &billingMode) != nil {
		return videoPricingQuotedModel{reason: "unsupported_pricing"}
	}
	var groups []string
	if json.Unmarshal(object["enable_groups"], &groups) != nil || !slices.Contains(groups, group) {
		return videoPricingQuotedModel{reason: "group_not_enabled"}
	}
	switch billingMode {
	case "per_second", "per_request":
		if raw, exists := object["video_pricing"]; exists && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return videoPricingQuotedModel{reason: "unsupported_pricing"}
		}
		value, ok := videoPricingNumber(object["model_price"])
		if !ok || !value.IsPositive() {
			return videoPricingQuotedModel{reason: "invalid_price"}
		}
		unit := VideoRelayPricePerSecond
		if billingMode == "per_request" {
			unit = VideoRelayPricePerItem
		}
		return videoPricingQuotedModel{mode: videoPricingMode{unit: unit, scalar: value, hasScalar: true}}
	case "video_multi":
		pricing, err := decodeVideoRelayObject(object["video_pricing"])
		if err != nil {
			return videoPricingQuotedModel{reason: "unsupported_pricing"}
		}
		for key := range pricing {
			switch key {
			case "output_per_second", "resolution_per_second", "per_request", "resolution_per_request",
				"ref_video_per_second", "resolution_ref_video_per_second", "with_ref_video_per_second", "resolution_with_ref_video_per_second",
				"with_ref_video_token_per_million", "resolution_with_ref_video_token_per_million":
			default:
				return videoPricingQuotedModel{reason: "unsupported_pricing"}
			}
		}
		quote := videoPricingQuotedModel{
			reference: readVideoPricingMode(pricing, "", "ref_video_per_second", "resolution_ref_video_per_second", true),
		}
		sec := readVideoPricingMode(pricing, VideoRelayPricePerSecond, "output_per_second", "resolution_per_second", false)
		item := readVideoPricingMode(pricing, VideoRelayPricePerItem, "per_request", "resolution_per_request", false)
		if sec.malformed || item.malformed || (sec.byRes != nil && !sec.positive) || (item.byRes != nil && !item.positive) {
			quote.reason = "invalid_price"
			return quote
		}
		switch {
		case sec.positive && item.positive:
			quote.reason = "unsupported_pricing"
		case sec.positive:
			quote.mode = sec
		case item.positive:
			quote.mode = item
		default:
			quote.reason = "invalid_price"
		}
		return quote
	default:
		return videoPricingQuotedModel{reason: "unsupported_pricing"}
	}
}

func buildVideoPricingPreview(prepared *PreparedVideoPricingPreview, body []byte, fetched time.Time) (*VideoPricingPreviewResult, error) {
	table, err := decodeVideoRelayObject(body)
	if err != nil || !bytes.Equal(bytes.TrimSpace(table["success"]), []byte("true")) {
		return nil, videoPricingUnknownFormat()
	}
	var rows []json.RawMessage
	if json.Unmarshal(table["data"], &rows) != nil || rows == nil {
		return nil, videoPricingUnknownFormat()
	}
	groupValues, err := decodeVideoRelayObject(table["group_ratio"])
	if err != nil {
		groupValues = nil
	}
	result := &VideoPricingPreviewResult{UpstreamGroups: []string{}, ConversionFactor: prepared.factor.String(), FetchedAt: fetched,
		Rows: make([]VideoPricingPreviewRow, 0, len(prepared.rows))}
	groupRatios := make(map[string]decimal.Decimal)
	for group, raw := range groupValues {
		if ratio, valid := videoPricingNumber(raw); group != "" && valid && ratio.IsPositive() {
			groupRatios[group] = ratio
			result.UpstreamGroups = append(result.UpstreamGroups, group)
		}
	}
	slices.Sort(result.UpstreamGroups)
	group := prepared.group
	if group == "" {
		if len(groupValues) == 1 && len(result.UpstreamGroups) == 1 {
			group = result.UpstreamGroups[0]
		} else if len(groupValues) > 1 && len(result.UpstreamGroups) != 0 {
			result.Reason = "group_selection_required"
		} else {
			result.Reason = "group_invalid"
		}
	}
	ratio, found := groupRatios[group]
	if !found && result.Reason == "" {
		result.Reason = "group_invalid"
	}
	if result.Reason == "" {
		result.UpstreamGroup, result.GroupRatio = group, ratio.String()
	}
	// Keep only finally used model quotes. Repeated names are ambiguous even
	// when their prices happen to be equal.
	quotes := make(map[string]videoPricingQuotedModel)
	if result.Reason == "" {
		wanted := make(map[string]bool)
		for _, row := range prepared.rows {
			wanted[row.model] = true
			for _, name := range row.spec.ModelsBySeconds {
				wanted[name] = true
			}
		}
		for _, raw := range rows {
			obj, err := decodeVideoRelayObject(raw)
			if err != nil {
				// Duplicate object keys cannot be safely disambiguated, in
				// particular when the name itself is duplicated.
				return nil, videoPricingUnknownFormat()
			}
			var name string
			if json.Unmarshal(obj["model_name"], &name) != nil || !wanted[name] {
				continue
			}
			if _, exists := quotes[name]; exists {
				quotes[name] = videoPricingQuotedModel{reason: "model_duplicate"}
				continue
			}
			quotes[name] = classifyVideoPricingModel(obj, group)
		}
	}
	for _, row := range prepared.rows {
		if result.Reason != "" {
			result.Rows = append(result.Rows, VideoPricingPreviewRow{Model: row.model, Spec: row.spec, OldCostRules: row.costs, CostInherited: row.costInherited, Segments: []VideoPricingPreviewSegment{}, Reason: result.Reason})
			continue
		}
		result.Rows = append(result.Rows, mergeVideoPricingRow(row, quotes, ratio.Mul(prepared.factor)))
	}
	if result.Reason == "" {
		referencePrices := collectVideoPricingReferencePrices(result.Rows, quotes)
		result.UpstreamReferenceVideoPrices = &referencePrices
	}
	payload, err := json.Marshal(result)
	if err == nil && len(payload) > videoPricingPreviewMaxOutput && result.UpstreamReferenceVideoPrices != nil {
		// Keep the original cost preview available if the display-only quotes do not fit.
		result.UpstreamReferenceVideoPrices = nil
		payload, err = json.Marshal(result)
	}
	if err != nil || len(payload) > videoPricingPreviewMaxOutput {
		return nil, videoPricingPreviewLimit()
	}
	return result, nil
}

func collectVideoPricingReferencePrices(rows []VideoPricingPreviewRow, quotes map[string]videoPricingQuotedModel) map[string]map[string]string {
	prices := make(map[string]map[string]string)
	for _, row := range rows {
		for _, segment := range row.Segments {
			byResolution := prices[segment.FinalModel]
			if _, found := byResolution[segment.Resolution]; found {
				continue
			}
			mode := quotes[segment.FinalModel].reference
			if mode.malformed {
				continue
			}
			price, reason := mode.quote(segment.Resolution)
			if reason != "" {
				continue
			}
			if byResolution == nil {
				byResolution = make(map[string]string)
				prices[segment.FinalModel] = byResolution
			}
			byResolution[segment.Resolution] = price.String()
		}
	}
	return prices
}

func videoPricingSegment(row videoPricingPreparedRow, resolution string, bounds videoRelaySecondsRange, quotes map[string]videoPricingQuotedModel, factor decimal.Decimal) VideoPricingPreviewSegment {
	final := VideoRelayModelForSeconds(row.model, row.spec.ModelsBySeconds, bounds.min)
	segment := VideoPricingPreviewSegment{Resolution: resolution, MinSeconds: bounds.min, MaxSeconds: bounds.max, FinalModel: final,
		OldRule: MatchVideoRelayPriceRule(row.costs, resolution, bounds.min, false)}
	quote, exists := quotes[final]
	if !exists {
		segment.Reason = "model_missing"
		return segment
	}
	if quote.reason != "" {
		segment.Reason = quote.reason
		return segment
	}
	upstream, reason := quote.mode.quote(resolution)
	if reason != "" {
		segment.Reason = reason
		return segment
	}
	segment.Unit, segment.UpstreamPrice = quote.mode.unit, upstream.String()
	converted, _, err := videoRelaySQLAmount(upstream.Mul(factor))
	if err != nil || converted <= 0 {
		segment.Reason = "price_limit"
		return segment
	}
	candidate := VideoRelayPriceRule{Resolution: resolution, MinSeconds: bounds.min, MaxSeconds: bounds.max, Unit: segment.Unit, Price: &converted}
	if _, _, err := candidate.Amount(candidate.MaxSeconds, 1); err != nil {
		segment.Reason = "price_limit"
		return segment
	}
	segment.Price = &converted
	return segment
}

func videoPricingSameEffectivePrice(segment VideoPricingPreviewSegment) bool {
	return segment.Price != nil && segment.OldRule != nil && segment.OldRule.Price != nil && segment.Unit == segment.OldRule.Unit && *segment.Price == *segment.OldRule.Price
}

func videoPricingIntersects(rule VideoRelayPriceRule, from, to int) bool {
	return rule.MinSeconds <= to && rule.MaxSeconds >= from
}

func videoPricingExactOverlap(rules []VideoRelayPriceRule, res string, from, to int) bool {
	for _, rule := range rules {
		if !rule.HasReferenceVideo && rule.Resolution == res && videoPricingIntersects(rule, from, to) {
			return true
		}
	}
	return false
}

// Add a candidate in actual spreadsheet/model order. A discrete gap is
// crossed solely for a completely known resolution and when doing so would
// not overlap any retained explicit cost interval.
func appendVideoPricingRule(out []VideoRelayPriceRule, next VideoRelayPriceRule, allKnown bool, kept []VideoRelayPriceRule) []VideoRelayPriceRule {
	if len(out) != 0 {
		last := &out[len(out)-1]
		if last.Resolution == next.Resolution && last.Unit == next.Unit && *last.Price == *next.Price &&
			(last.MaxSeconds+1 == next.MinSeconds || allKnown && !videoPricingExactOverlap(kept, next.Resolution, last.MaxSeconds+1, next.MinSeconds-1)) {
			last.MaxSeconds = next.MaxSeconds
			return out
		}
	}
	return append(out, next)
}

func mergeVideoPricingRow(row videoPricingPreparedRow, quotes map[string]videoPricingQuotedModel, factor decimal.Decimal) VideoPricingPreviewRow {
	result := VideoPricingPreviewRow{Model: row.model, Spec: row.spec, OldCostRules: row.costs, CostInherited: row.costInherited,
		Segments: make([]VideoPricingPreviewSegment, 0, len(row.segments)*len(row.spec.Resolutions))}
	kept := slices.Clone(row.costs)
	var additions []VideoRelayPriceRule
	allUnchanged := true
	for _, resolution := range row.spec.Resolutions {
		start := len(result.Segments)
		allKnown, changed := true, false
		for _, bounds := range row.segments {
			segment := videoPricingSegment(row, resolution, bounds, quotes, factor)
			allKnown = allKnown && segment.Price != nil
			changed = changed || segment.Price != nil && !videoPricingSameEffectivePrice(segment)
			result.Segments = append(result.Segments, segment)
		}
		segments := result.Segments[start:]
		if allKnown && changed {
			// Full coverage permits replacing an old wider interval if it
			// intersects any actually allowed second, never just a gap.
			remaining := make([]VideoRelayPriceRule, 0, len(kept))
			for _, rule := range kept {
				if !rule.HasReferenceVideo && rule.Resolution == resolution && slices.ContainsFunc(segments, func(segment VideoPricingPreviewSegment) bool {
					return videoPricingIntersects(rule, segment.MinSeconds, segment.MaxSeconds)
				}) {
					result.RemovedCostRules = append(result.RemovedCostRules, rule)
				} else {
					remaining = append(remaining, rule)
				}
			}
			kept = remaining
		}
		for i := range segments {
			segment := &segments[i]
			if segment.Price == nil {
				allUnchanged = false
				continue
			}
			if (!allKnown || !changed) && videoPricingSameEffectivePrice(*segment) {
				segment.Reason = "unchanged"
				continue
			}
			allUnchanged = false
			if !allKnown && videoPricingExactOverlap(kept, resolution, segment.MinSeconds, segment.MaxSeconds) {
				segment.Reason = "conflict"
				continue
			}
			candidate := VideoRelayPriceRule{Resolution: resolution, MinSeconds: segment.MinSeconds, MaxSeconds: segment.MaxSeconds, Unit: segment.Unit, Price: segment.Price}
			additions = appendVideoPricingRule(additions, candidate, allKnown, kept)
		}
	}
	if len(additions) == 0 {
		result.Reason = "no_applicable_price"
		if allUnchanged {
			result.Reason = "unchanged"
		}
		return result
	}
	candidate := append(kept, additions...)
	normalized, err := NormalizeVideoRelayPriceRules(candidate, true)
	if err != nil {
		// A rule count or any other original constraint is never worked
		// around by dropping existing costs or truncating suggestions.
		result.RemovedCostRules = nil
		result.Reason = "rules_limit"
		return result
	}
	result.CostRules = normalized
	return result
}

// ScopedVideoPricingPreviewRequest contains only caller-selected account/model
// identifiers and pricing inputs. Connection details are taken from the saved account.
type ScopedVideoPricingPreviewRequest struct {
	AccountID        int64    `json:"account_id"`
	Models           []string `json:"models"`
	ConversionFactor string   `json:"conversion_factor"`
	UpstreamGroup    string   `json:"upstream_group"`
}

func PrepareScopedVideoPricingPreview(account *Account, req ScopedVideoPricingPreviewRequest) (*PreparedVideoPricingPreview, error) {
	if account == nil || account.ID != req.AccountID || account.Platform != PlatformOpenAI || account.Type != AccountTypeAPIKey {
		return nil, videoPricingInvalidDraft("")
	}
	row, safe := ScopedVideoConfig(account)
	if !safe || row == nil {
		return nil, videoPricingInvalidDraft("")
	}
	selected := map[string]bool{}
	if raw := account.Credentials["model_mapping"]; raw != nil {
		b, e := json.Marshal(raw)
		var mapping map[string]string
		if e != nil || adminaccess.DecodeStrictJSON(b, &mapping) != nil {
			return nil, videoPricingInvalidDraft("")
		}
		for _, v := range mapping {
			if videoPricingExactModel(v) {
				selected[v] = true
			}
		}
	}
	overrides, _ := videoRelayObject(row["model_overrides"])
	draft := pickVideoRelaySettings(row, nil, append(slices.Clone(videoRelaySpecKeys), videoRelayMetadataKeys...))
	rows := map[string]any{}
	for _, model := range req.Models {
		raw, exists := overrides[model]
		if !videoPricingExactModel(model) || (!selected[model] && !exists) {
			return nil, videoPricingInvalidDraft("")
		}
		if exists {
			r, ok := videoRelayObject(raw)
			if !ok {
				return nil, videoPricingInvalidDraft("")
			}
			rows[model] = pickVideoRelaySettings(r, nil, append(slices.Clone(videoRelaySpecKeys), videoRelayMetadataKeys...))
		}
	}
	if len(rows) > 0 {
		draft["model_overrides"] = rows
	}
	return PrepareVideoPricingPreview(VideoPricingPreviewRequest{BaseURL: account.GetCredential("base_url"), ProxyID: account.ProxyID, OpenAIVideos: draft, Models: req.Models, ConversionFactor: req.ConversionFactor, UpstreamGroup: req.UpstreamGroup})
}
