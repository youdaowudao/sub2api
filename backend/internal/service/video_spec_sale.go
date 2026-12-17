package service

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
)

// VideoSpecPause belongs to a group and public model. It never changes a price rule.
type VideoSpecPause struct {
	Resolution string `json:"resolution"`
	Min        int    `json:"min_seconds"`
	Max        int    `json:"max_seconds"`
	WithVideo  *bool  `json:"with_video"`
}

func (p VideoSpecPause) valid() bool {
	res, ok := NormalizeVideoRelayResolution(p.Resolution)
	return ok && res == p.Resolution && p.Min > 0 && p.Max >= p.Min && p.Max <= math.MaxInt32 && p.WithVideo != nil
}
func (p VideoSpecPause) matches(res string, with bool) bool {
	return p.WithVideo != nil && *p.WithVideo == with && p.Resolution == res
}

type videoPauses []VideoSpecPause

func (g *Group) specPauses(model string) videoPauses {
	if g == nil || !VideoRelayGroup(g.Platform, g.ModelPricing) || len(g.VideoPresentation) == 0 {
		return nil
	}
	lookup := func(name string) videoPauses {
		if v := g.VideoPresentation[name].PausedSpecs; len(v) > 0 {
			return v
		}
		for id, e := range g.VideoPresentation {
			if len(e.PausedSpecs) > 0 && strings.EqualFold(name, id) {
				return e.PausedSpecs
			}
		}
		return nil
	}
	if v := lookup(model); len(v) > 0 {
		return v
	}
	if base, ok := normalizePricingModelNameForLookup(model); ok && matchGroupModelPricingOnce(g, model, true) == nil {
		return lookup(base)
	}
	return nil
}

func (pauses videoPauses) contains(res string, sec int, with bool) bool {
	for _, p := range pauses {
		if p.matches(res, with) && sec >= p.Min && sec <= p.Max {
			return true
		}
	}
	return false
}

// Cut only at interval edges, including when price rules are later split or merged.
func (pauses videoPauses) available(res string, with bool, r videoRelaySecondsRange) []videoRelaySecondsRange {
	parts := []videoRelaySecondsRange{r}
	for _, p := range pauses {
		if !p.matches(res, with) || p.Min > r.max || p.Max < r.min {
			continue
		}
		var next []videoRelaySecondsRange
		for _, part := range parts {
			if p.Min > part.max || p.Max < part.min {
				next = append(next, part)
				continue
			}
			if p.Min > part.min {
				next = append(next, videoRelaySecondsRange{part.min, p.Min - 1})
			}
			if p.Max < part.max {
				next = append(next, videoRelaySecondsRange{p.Max + 1, part.max})
			}
		}
		parts = next
	}
	return parts
}

func (pauses videoPauses) filter(rows []VideoModelCombination) []VideoModelCombination {
	if len(pauses) == 0 {
		return rows
	}
	var out []VideoModelCombination
	for _, c := range rows {
		with := c.References.MinVideos > 0
		if len(c.Seconds.Values) > 0 {
			c.Seconds.Values = slices.DeleteFunc(slices.Clone(c.Seconds.Values), func(s int) bool { return pauses.contains(c.Resolution, s, with) })
			if len(c.Seconds.Values) > 0 {
				out = append(out, c)
			}
			continue
		}
		key := videoOfficialKey(c, 0)
		for _, part := range pauses.available(c.Resolution, with, videoRelaySecondsRange{c.Seconds.Min, c.Seconds.Max}) {
			row := c
			row.originalSlot = key
			row.Seconds = VideoModelSeconds{Min: part.min, Max: part.max}
			out = append(out, row)
		}
	}
	return out
}

func updateVideoSpecSale(g *Group, req saleRequest, entry ScopedGroupPriceRow, found bool) error {
	p := *req.Spec
	pauses := g.VideoPresentation[req.Model].PausedSpecs
	if req.Action == "resume" {
		i := slices.IndexFunc(pauses, func(old VideoSpecPause) bool {
			return old.matches(p.Resolution, *p.WithVideo) && old.Min == p.Min && old.Max == p.Max
		})
		if i < 0 {
			return errSaleTarget
		}
		pauses = slices.Delete(slices.Clone(pauses), i, i+1)
	} else {
		if !found {
			return errSalePrice
		}
		card := matchGroupModelPricingForRelay(g, req.Model, true)
		if card == nil {
			return errSalePrice
		}
		for sec := p.Min; sec <= p.Max; {
			rule := videoRelaySellingRule(card, p.Resolution, sec, *p.WithVideo)
			if rule == nil {
				return errSalePrice
			}
			if rule.MaxSeconds >= p.Max {
				break
			}
			sec = rule.MaxSeconds + 1
		}
		for _, old := range pauses {
			if old.matches(p.Resolution, *p.WithVideo) && old.Min <= p.Max && p.Min <= old.Max {
				return errSaleTarget
			}
		}
		pauses = append(slices.Clone(pauses), p)
	}
	if len(pauses) == 0 {
		delete(entry, "paused_specs")
	} else {
		entry.Set("paused_specs", pauses)
	}
	return nil
}

// A malformed note or comparison must not silently reopen valid paused tiers.
func recoverVideoPauses(raw json.RawMessage) VideoModelPresentation {
	var v struct {
		Paused bool              `json:"paused"`
		Specs  []json.RawMessage `json:"paused_specs"`
	}
	_ = json.Unmarshal(raw, &v)
	entry := VideoModelPresentation{Paused: v.Paused}
	for _, b := range v.Specs {
		var p VideoSpecPause
		if json.Unmarshal(b, &p) == nil && p.valid() {
			entry.PausedSpecs = append(entry.PausedSpecs, p)
		}
	}
	return entry
}

// Only announce suspended intervals intersecting otherwise sellable supply.
type VideoSaleNotice struct {
	Resolution string            `json:"resolution"`
	Seconds    VideoModelSeconds `json:"seconds"`
	WithVideo  bool              `json:"with_video"`
}

func (pauses videoPauses) notices(rows []VideoModelCombination) []VideoSaleNotice {
	var out []VideoSaleNotice
	for _, p := range pauses {
		for _, row := range rows {
			if !p.matches(row.Resolution, row.References.MinVideos > 0) {
				continue
			}
			s := row.Seconds
			if len(s.Values) > 0 {
				s.Values = slices.DeleteFunc(slices.Clone(s.Values), func(n int) bool { return n < p.Min || n > p.Max })
				if len(s.Values) == 0 {
					continue
				}
			} else {
				s.Min = max(s.Min, p.Min)
				s.Max = min(s.Max, p.Max)
				if s.Min > s.Max {
					continue
				}
			}
			out = append(out, VideoSaleNotice{row.Resolution, s, *p.WithVideo})
		}
	}
	return out
}
