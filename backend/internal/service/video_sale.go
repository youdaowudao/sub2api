package service

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var (
	errSaleTarget      = infraerrors.BadRequest("VIDEO_SALE_TARGET", "无法安全定位视频型号，请核对分组及完整型号")
	errSaleUnavailable = infraerrors.ServiceUnavailable("VIDEO_SALE_UNAVAILABLE", "当前无法核对视频规格，请稍后重试")
	errSaleDisabled    = infraerrors.Conflict("VIDEO_SALE_DISABLED", "分组未启用视频销售")
	errSaleAllowlist   = infraerrors.Conflict("VIDEO_SALE_ALLOWLIST", "请核对分组白名单和通配规则")
	errSalePrice       = infraerrors.Conflict("VIDEO_SALE_NO_PRICE", "请先补充该型号售价")
)

func VideoPausedError() *VideoRelayError {
	return &VideoRelayError{Status: http.StatusForbidden, Code: "permission_error", Message: "该型号已暂停销售，本次未提交、未扣费，请选择其他在售型号"}
}

func (g *Group) HasPausedVideo() bool {
	if g == nil || !VideoRelayGroup(g.Platform, g.ModelPricing) {
		return false
	}
	for _, v := range g.VideoPresentation {
		if v.Paused {
			return true
		}
	}
	return false
}

func (g *Group) VideoPaused(model string) bool {
	if g == nil || !VideoRelayGroup(g.Platform, g.ModelPricing) || len(g.VideoPresentation) == 0 {
		return false
	}
	check := func(id string) bool {
		if g.VideoPresentation[id].Paused {
			return true
		}
		for k, entry := range g.VideoPresentation {
			if entry.Paused && strings.EqualFold(k, id) {
				return true
			}
		}
		return false
	}
	if check(model) {
		return true
	}
	stripped, ok := normalizePricingModelNameForLookup(model)
	return ok && check(stripped) && matchGroupModelPricingOnce(g, model, true) == nil
}

func canCheckMissingVideoPrice(g *Group) bool {
	return g.IsActive() && g.Platform == PlatformOpenAI && g.SubscriptionType == "standard" && GroupAllowsImageGeneration(g) && !HasVideoRelayGroupPrice(g.Platform, g.ModelPricing)
}

type saleRequest struct {
	Spec   *VideoSpecPause `json:"spec,omitempty"`
	Model  string          `json:"model"`
	Action string          `json:"action"`
}

func parseVideoSale(fields ScopedGroupPriceRow, policy *adminaccess.Policy, id int64) (saleRequest, error) {
	var req saleRequest
	if len(fields) != 2 || fields["expected_updated_at"] == nil || adminaccess.DecodeStrictJSON(fields["video_sale_patch"], &req) != nil || !validVideoPresentationID(req.Model) || strings.Contains(req.Model, "*") {
		return req, errSaleTarget
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(fields["video_sale_patch"], &raw) != nil || raw["spec"] != nil && (req.Spec == nil || !req.Spec.valid() || req.Action == "delist") {
		return req, errSaleTarget
	}
	permission := adminaccess.VideoSaleWrite
	switch req.Action {
	case "delist":
		permission = adminaccess.VideoSaleDelist
	case "pause", "resume":
	default:
		return req, errSaleTarget
	}
	if policy != nil && !policy.VideoFullFor(id) && !policy.VideoModels(permission, id, PlatformOpenAI)[req.Model] {
		return req, infraerrors.Forbidden("SCOPED_GROUP_FORBIDDEN", "销售操作未授权")
	}
	return req, nil
}

type videoResumeSource struct {
	lanes  []*Account
	lookup *channelLookup
}
type resumeSourceKey struct{}

// Obtain supply before taking the group lock. Only the group row read under
// lock determines the current authorization, price, privacy and allowlist.
func (s *ModelPlazaService) PrepareVideoSale(ctx context.Context, id int64, fields ScopedGroupPriceRow) (context.Context, error) {
	var policy *adminaccess.Policy
	if p := adminaccess.RestrictedFromContext(ctx); p != nil {
		policy = &p.Policy
	}
	req, err := parseVideoSale(fields, policy, id)
	if err != nil || req.Action != "resume" || req.Spec != nil {
		return ctx, err
	}
	if s == nil || s.videoGateway == nil {
		return ctx, errSaleUnavailable
	}
	lanes, _, err := s.videoGateway.videoCatalogLanes(ctx, &Group{ID: id})
	if err != nil {
		return ctx, errSaleUnavailable
	}
	src := &videoResumeSource{lanes: lanes}
	if len(lanes) > 0 {
		src.lookup, err = s.videoPanelChannelLoader(ctx)(id)
		if err != nil {
			return ctx, errSaleUnavailable
		}
	}
	return context.WithValue(ctx, resumeSourceKey{}, src), nil
}

func (src *videoResumeSource) check(g *Group, m string) error {
	if !g.IsActive() || !GroupAllowsImageGeneration(g) {
		return errSaleDisabled
	}
	if !g.ModelAllowlist.Allows(m) {
		return errSaleAllowlist
	}
	card := matchGroupModelPricingForRelay(g, m, true)
	if card == nil || card.BillingMode != BillingModeVideo {
		return errSalePrice
	}
	if src == nil {
		return errSaleUnavailable
	}
	lanes := src.lanes
	if g.RequirePrivacySet {
		lanes = slices.DeleteFunc(slices.Clone(lanes), func(a *Account) bool { return !a.IsPrivacySet() })
	}
	diag := &videoCatalogDiagnostics{}
	rate := func() float64 { return resolveVideoRateMultiplier(&APIKey{Group: g}, g.RateMultiplier) }
	if len(videoCatalogCombinationsWithDiag(g.ID, m, card, lanes, src.lookup, rate, nil, videoRelayDynamicBillingAvailable, diag, nil)) > 0 {
		return nil
	}
	md := diag.models[m]
	if len(md.routes) == 0 && !md.invalid {
		return infraerrors.Conflict("VIDEO_SALE_NO_ROUTE", "没有可用供货，请核对线路")
	}
	if md.passed == 0 && md.blocked > 0 {
		return infraerrors.Conflict("VIDEO_SALE_CHANNEL", "渠道受限，请核对渠道配置")
	}
	return infraerrors.Conflict("VIDEO_SALE_SPEC", "没有可售规格，请核对供货和销售规格")
}

func ApplyVideoSalePatch(ctx context.Context, row, fields ScopedGroupPriceRow, policy *adminaccess.Policy, id int64) (ScopedGroupPriceRow, error) {
	src, _ := ctx.Value(resumeSourceKey{}).(*videoResumeSource)
	return applyVideoSale(row, fields, policy, id, src)
}

func applyVideoSale(row, fields ScopedGroupPriceRow, policy *adminaccess.Policy, id int64, src *videoResumeSource) (ScopedGroupPriceRow, error) {
	req, err := parseVideoSale(fields, policy, id)
	if err != nil {
		return nil, err
	}
	if policy != nil && !policy.VideoFullFor(id) && row.Text("platform") != PlatformOpenAI {
		return nil, infraerrors.Forbidden("SCOPED_GROUP_FORBIDDEN", "销售操作未授权")
	}
	if err = validateVideoGroupPatchTime(row, fields, nil); err != nil {
		return nil, err
	}
	g, err := videoGroupFromRow(row, id)
	if err != nil {
		return nil, err
	}
	m := req.Model
	entries, err := rawVideoEntries(row["video_presentation"])
	if err != nil {
		return nil, err
	}
	for k := range entries {
		if k != m && strings.EqualFold(k, m) {
			return nil, errSaleTarget
		}
	}
	entry, err := rawVideoEntries(entries[m])
	if err != nil {
		return nil, err
	}
	paused := g.VideoPresentation[m].Paused
	found := false
	for _, card := range g.ModelPricing {
		for _, name := range card.Models {
			if normalizeChannelPricingModelName(name) != normalizeChannelPricingModelName(m) {
				continue
			}
			if found || name != m || card.BillingMode != BillingModeVideo || (card.Platform != "" && card.Platform != PlatformOpenAI) {
				return nil, errSaleTarget
			}
			found = true
		}
	}
	if req.Spec != nil {
		if err = updateVideoSpecSale(g, req, entry, found); err != nil {
			return nil, err
		}
	} else {
		if !found && (!paused || req.Action != "delist") {
			return nil, errSalePrice
		}
		if req.Action == "delist" {
			if !g.ModelAllowlist.Enabled {
				return nil, errSaleAllowlist
			}
			list := g.ModelAllowlist
			list.Models = slices.DeleteFunc(slices.Clone(list.Models), func(name string) bool { return strings.EqualFold(strings.TrimSpace(name), m) })
			if len(list.Models) == 0 {
				return nil, infraerrors.Conflict("VIDEO_SALE_EMPTY_LIST", "下架后白名单将为空，请先调整分组")
			}
			if _, err = normalizeGroupModelAllowlist(list); err != nil || list.Allows(m) {
				return nil, errSaleAllowlist
			}
			delete(entries, m)
			changes := videoEntryChanges(row, entries)
			if !ScopedGroupJSONEqual(row["model_allowlist"], mustVideoJSON(list)) {
				changes.Set("model_allowlist", list)
			}
			if found {
				patch := map[string]any{"remove": []scopedPriceTarget{{Platform: PlatformOpenAI, Models: []string{m}}}}
				raw, err := scopedPriceCardPatch(row["model_pricing"], mustVideoJSON(patch), PlatformOpenAI)
				if err != nil {
					return nil, errSaleTarget
				}
				g.ModelPricing = nil
				if err = json.Unmarshal(raw, &g.ModelPricing); err != nil {
					return nil, errSaleTarget
				}
				changes["model_pricing"] = raw
			}
			if matchGroupModelPricingForRelay(g, m, true) != nil {
				return nil, infraerrors.Conflict("VIDEO_SALE_FALLBACK", "其他价卡仍会匹配该型号，请先调整分组")
			}
			return changes, nil
		}
		if paused != (req.Action == "resume") {
			return nil, errSaleTarget
		}
		if paused {
			if err = src.check(g, m); err != nil {
				return nil, err
			}
			delete(entry, "paused")
		} else {
			entry.Set("paused", true)
		}
	}
	if len(entry) == 0 {
		delete(entries, m)
	} else {
		entries.Set(m, entry)
	}
	return videoEntryChanges(row, entries), nil
}

func mustVideoJSON(v any) json.RawMessage { b, _ := json.Marshal(v); return b }

func videoGroupFromRow(row ScopedGroupPriceRow, id int64) (*Group, error) {
	if !isVideoRelayGroupPlatform(row.Text("platform")) || row.Text("subscription_type") != "standard" {
		return nil, ErrGroupNotFound
	}
	_, cards, err := decodeScopedPriceCards(row["model_pricing"], PlatformOpenAI)
	if err != nil {
		return nil, err
	}
	presentation, invalid := DecodeVideoPresentationChecked(row["video_presentation"])
	if invalid {
		return nil, ErrVideoPresentationInvalid
	}
	g := &Group{ID: id, Platform: row.Text("platform"), Status: row.Text("status"), SubscriptionType: "standard", ModelPricing: cards,
		RequirePrivacySet: row.Bool("require_privacy_set"), AllowImageGeneration: row.Bool("allow_image_generation"), RateMultiplier: row.Number("rate_multiplier"), VideoRateIndependent: row.Bool("video_rate_independent"), VideoRateMultiplier: row.Number("video_rate_multiplier"), VideoPresentation: presentation}
	if len(row["model_allowlist"]) > 0 && json.Unmarshal(row["model_allowlist"], &g.ModelAllowlist) != nil {
		return nil, ErrScopedGroupPricingStored
	}
	return g, nil
}
