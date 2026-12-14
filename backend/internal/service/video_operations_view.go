package service

import (
	"context"
	"slices"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/shopspring/decimal"
)

type videoViewKey struct{}
type VideoOperationsView struct {
	catalog    *ModelPlazaService
	permission string
}

func (s *ModelPlazaService) WithVideoView(ctx context.Context, view string) (context.Context, error) {
	p := adminaccess.RestrictedFromContext(ctx)
	var perm string
	switch view {
	case "official":
		perm = adminaccess.VideoOfficialRead
	case "sale":
		perm = adminaccess.VideoSaleRead
	default:
		return ctx, errSaleTarget
	}
	if p == nil || (!p.Policy.HasVideoFull() && len(p.Policy.RulesFor(perm)) == 0) {
		return ctx, ErrGroupNotFound
	}
	if s == nil || s.videoGateway == nil {
		return ctx, errSaleUnavailable
	}
	return context.WithValue(ctx, videoViewKey{}, &VideoOperationsView{catalog: s, permission: perm}), nil
}
func VideoViewFromContext(ctx context.Context) *VideoOperationsView {
	view, _ := ctx.Value(videoViewKey{}).(*VideoOperationsView)
	return view
}

type videoViewSlot struct {
	VideoOfficialSlot
	SecondsRange  VideoModelSeconds `json:"duration"`
	Unit          string            `json:"unit"`
	ReferenceMode string            `json:"reference_billing_mode,omitempty"`
	WithVideo     bool              `json:"with_video"`
	Aspect        []string          `json:"required_aspect_ratios,omitempty"`
}

func officialView(model *VideoModelSpec, saved map[string]VideoOfficialComparison, before ...VideoModelCombination) map[string]any {
	var combos []VideoModelCombination
	if model != nil {
		combos = model.Combinations
	}
	slots := []videoViewSlot{}
	preview := []map[string]any{}
	seen := map[string]bool{}
	for _, slot := range videoOfficialSlots(combos) {
		combo := combos[slot.CombinationIndex]
		slots = append(slots, videoViewSlot{slot, combo.Seconds, combo.Price.Unit, combo.Price.ReferenceBillingMode, combo.References.MinVideos > 0, combo.RequiredAspectRatios})
		seen[slot.Key] = true
		item := map[string]any{"position": slot.VideoOfficialPosition}
		c, ok := saved[slot.Key]
		switch {
		case !ok:
			item["reason"] = "missing"
		case !c.validFor(slot.Key):
			item["reason"] = "invalid"
		case c.Unavailable:
			item["unavailable"] = true
		default:
			if c.valid() {
				item["amount"] = c.Amount
				item["discount"] = officialFold(decimal.NewFromFloat(combo.Price.Amount), c.Amount)
			}
			if len(c.Examples) == 0 {
				break
			}
			contexts := videoOfficialContexts([]VideoModelCombination{combo}, map[string]VideoOfficialComparison{slot.Key: c})
			if len(contexts) > 0 {
				item["examples"] = contexts[0].Examples
			}
			if len(contexts) == 0 || len(contexts[0].Examples) < len(c.Examples) {
				item["reason"] = "example_mismatch"
			}
		}
		preview = append(preview, item)
	}
	paused := []string{}
	for _, slot := range videoOfficialSlots(before) {
		if !seen[slot.Key] {
			paused = append(paused, slot.Key)
			seen[slot.Key] = true
		}
	}
	old := []string{}
	for key := range saved {
		if !seen[key] {
			old = append(old, key)
		}
	}
	slices.Sort(old)
	return map[string]any{"official_comparisons": saved, "official_slots": slots, "preview": preview, "paused_keys": paused, "unmatched_keys": old, "price_basis": "group_default"}
}

// Project only explicitly authorized fields. Never return internal diagnostics,
// account metadata, pricing cards or the complete group DTO in this view.
func (v *VideoOperationsView) Project(ctx context.Context, id int64, row ScopedGroupPriceRow) (ScopedGroupPriceRow, error) {
	p := adminaccess.RestrictedFromContext(ctx)
	if p == nil {
		return nil, ErrGroupNotFound
	}
	allowed := p.Policy.VideoModels(v.permission, id, row.Text("platform"))
	full := p.Policy.VideoFullFor(id)
	if !full && len(allowed) == 0 {
		return nil, ErrGroupNotFound
	}
	g, err := videoGroupFromRow(row, id)
	if err != nil {
		return nil, err
	}
	official := v.permission == adminaccess.VideoOfficialRead
	diag := &videoCatalogDiagnostics{allowed: allowed, checkMissingOnly: !official && canCheckMissingVideoPrice(g)}
	if full {
		diag.allowed = nil
	}
	var videos map[string]*VideoModelSpec
	if g.IsActive() {
		load := v.catalog.videoPanelChannelLoader(ctx)
		videos, err = v.catalog.videoGateway.videoCatalogForGroupWithSources(ctx, g, func() (*channelLookup, error) { return load(id) }, func() float64 { return resolveVideoRateMultiplier(&APIKey{Group: g}, g.RateMultiplier) }, nil, diag)
		if err != nil {
			return nil, errSaleUnavailable
		}
	}
	result := map[string]any{}
	reasons := map[string][]string{}
	if !official && g.IsActive() && GroupAllowsImageGeneration(g) {
		var cards []ChannelModelPricing
		for _, card := range g.ModelPricing {
			if card.BillingMode == BillingModeVideo {
				cards = append(cards, card)
			}
		}
		for _, issue := range videoCatalogIssues(g, cards, sortedVideoCatalogModels(videos), diag) {
			kind := issue.Kind
			if issue.Restriction != "" {
				kind = issue.Restriction
			}
			reasons[issue.Model] = append(reasons[issue.Model], kind)
		}
	}
	if full {
		for m := range videos {
			allowed[m] = true
		}
		for m := range g.VideoPresentation {
			allowed[m] = true
		}
		for m := range diag.models {
			allowed[m] = true
		}
		for m := range reasons {
			allowed[m] = true
		}
		for _, card := range g.ModelPricing {
			if card.BillingMode == BillingModeVideo {
				for _, m := range card.Models {
					if !strings.Contains(m, "*") {
						allowed[m] = true
					}
				}
			}
		}
	}
	for m := range allowed {
		if official {
			result[m] = officialView(videos[m], g.VideoPresentation[m].OfficialComparisons, diag.beforePause[m]...)
			continue
		}
		state := "unconfigured"
		switch {
		case g.VideoPaused(m):
			state = "paused"
		case !g.IsActive() || !GroupAllowsImageGeneration(g):
			state = "disabled"
		case videos[m] != nil:
			state = "selling"
		case len(diag.beforePause[m]) > 0:
			state = "paused"
		case len(reasons[m]) > 0:
			state = "pending"
		}
		info := map[string]any{"status": state, "reasons": reasons[m]}
		if paused := g.VideoPresentation[m].PausedSpecs; len(paused) > 0 {
			info["paused_specs"] = paused
		}
		result[m] = info
	}
	out := ScopedGroupPriceRow{"id": row["id"], "updated_at": row["updated_at"]}
	out.Set("video_models", result)
	return out, nil
}
