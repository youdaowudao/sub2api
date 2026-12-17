package service

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var errVideoSuccessInvalid = infraerrors.BadRequest("VIDEO_SUCCESS_INVALID", "统计未保存，请核对范围、时间和成功率或样本数")

type VideoSuccessManual struct {
	Supply string               `json:"supply"`
	Manual []VideoSuccessRecord `json:"manual"`
}

type VideoSuccessRecord struct {
	Scope     string    `json:"scope"`
	Kind      string    `json:"kind"`
	RealOnly  bool      `json:"real_only"`
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"`
	UpdatedAt time.Time `json:"updated_at"`
	ExpiresAt time.Time `json:"expires_at"`
	Successes *int      `json:"successes,omitempty"`
	Requests  *int      `json:"requests,omitempty"`
	Percent   *float64  `json:"percent,omitempty"`
}

// Only these normalized fields may leave the service in a public catalog.
type VideoSuccessDisplay struct {
	Source    string    `json:"source"`
	Scope     string    `json:"scope"`
	Kind      string    `json:"kind"`
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"`
	UpdatedAt time.Time `json:"updated_at"`
	ExpiresAt time.Time `json:"expires_at"`
	Successes *int      `json:"successes,omitempty"`
	Requests  *int      `json:"requests,omitempty"`
	Percent   float64   `json:"percent"`
}

func (r VideoSuccessRecord) display(scope string, now time.Time) *VideoSuccessDisplay {
	if r.Scope == "" || (r.Kind != "output" && r.Kind != "accepted") ||
		r.Start.IsZero() || !r.Start.Before(r.End) || r.End.After(r.UpdatedAt) || r.UpdatedAt.After(now) || !now.Before(r.ExpiresAt) ||
		(r.Scope == "model" && r.End.Sub(r.Start) != 7*24*time.Hour) {
		return nil
	}
	d := &VideoSuccessDisplay{Scope: scope, Kind: r.Kind, Start: r.Start, End: r.End, UpdatedAt: r.UpdatedAt, ExpiresAt: r.ExpiresAt}
	switch {
	case r.Successes != nil && r.Requests != nil && *r.Requests > 0 && *r.Successes >= 0 && *r.Successes <= *r.Requests:
		d.Successes, d.Requests = r.Successes, r.Requests
		d.Percent = math.Round(10000*float64(*r.Successes)/float64(*r.Requests)) / 100
	case r.Successes == nil && r.Requests == nil && r.Percent != nil && *r.Percent >= 0 && *r.Percent <= 100:
		d.Percent = *r.Percent
	default:
		return nil
	}
	return d
}

func videoSuccessScope(c VideoModelCombination) string {
	seconds := fmt.Sprintf("%d-%d", c.Seconds.Min, c.Seconds.Max)
	if len(c.Seconds.Values) > 0 {
		values := make([]string, len(c.Seconds.Values))
		for i, v := range c.Seconds.Values {
			values[i] = strconv.Itoa(v)
		}
		seconds = strings.Join(values, ",")
	}
	return fmt.Sprintf("%s/%s/%t", c.Resolution, seconds, c.References.MinVideos > 0)
}

func applyVideoSuccess(rows []VideoModelCombination, records []VideoSuccessRecord, now time.Time, source string) {
	if len(records) == 0 {
		return
	}
	latest := make(map[string]VideoSuccessRecord)
	for _, r := range records {
		if old, ok := latest[r.Scope]; !ok || !r.UpdatedAt.Before(old.UpdatedAt) {
			latest[r.Scope] = r
		}
	}
	for i, c := range rows {
		if c.UpstreamSuccess != nil {
			continue
		}
		for j, key := range []string{videoSuccessScope(c), c.Resolution, "model"} {
			if record, ok := latest[key]; ok {
				if d := record.display([]string{"spec", "resolution", "model"}[j], now); d != nil {
					d.Source = source
					rows[i].UpstreamSuccess = d
				}
				break
			}
		}
	}
}

// Capture the actual sale segments before equivalent rows from different lanes merge.
type videoSuccessSupply struct {
	snapshot      bool
	collectStats  bool
	statsSegments []videoStatsSegment
	parts         []string
	incomplete    bool
}

const VideoSuccessRouteKey = "video_success_route_digest"

// Scheduler metadata keeps the base URL and API key but omits header overrides.
// Bind the complete route before the scheduler filters those headers.
func VideoSuccessRoute(account *Account) string {
	if account.Platform != PlatformOpenAI || account.Credentials[OpenAIVideoRelayCredentialsKey] == nil {
		return ""
	}
	bearer := strings.TrimSpace(account.GetOpenAIProtocolAPIKey())
	if bearer == "" {
		return ""
	}
	collection, err := canonicalVideoRelayCollectionURL(strings.TrimSpace(account.GetCredential("base_url")))
	if err != nil {
		return ""
	}
	_, _, route := videoRelayRouteFingerprints(account, collection, bearer)
	return route
}

func (parts *videoSuccessSupply) add(account *Account, base string, settings OpenAIVideoRelaySettings, segments []videoCatalogSegment) {
	var route string
	if parts.snapshot {
		route = account.GetCredential(VideoSuccessRouteKey)
	} else {
		route = VideoSuccessRoute(account)
	}
	if route == "" {
		parts.incomplete = true
		return
	}
	var host string
	if parts.collectStats {
		if collection, err := canonicalVideoRelayCollectionURL(strings.TrimSpace(account.GetCredential("base_url"))); err == nil &&
			collection.Scheme == "https" && collection.Port() == "" {
			host = collection.Hostname()
		}
	}
	for _, seg := range segments {
		model := VideoRelayModelForSeconds(base, settings.ModelsBySeconds, seg.bounds.min)
		if parts.collectStats {
			parts.statsSegments = append(parts.statsSegments, videoStatsSegment{host: host, model: model, bounds: seg.bounds,
				resolution: seg.row.Resolution, withVideo: seg.row.References.MinVideos > 0})
		}
		parts.parts = append(parts.parts, videoRelayFingerprint(strconv.FormatInt(account.ID, 10), route, base,
			model, seg.row.Resolution,
			strconv.Itoa(seg.bounds.min), strconv.Itoa(seg.bounds.max), strconv.FormatBool(seg.row.References.MinVideos > 0)))
	}
}

func (s videoSuccessSupply) id(group int64, model string) string {
	parts := s.parts
	if s.incomplete || len(parts) == 0 {
		return ""
	}
	slices.Sort(parts)
	return videoRelayFingerprint(strconv.FormatInt(group, 10), model, videoRelayFingerprint(slices.Compact(parts)...))
}

type videoSuccessCatalogKey struct{}

func withVideoSuccess(ctx context.Context, manage bool) context.Context {
	return context.WithValue(ctx, videoSuccessCatalogKey{}, manage)
}

type videoStatsSegment struct {
	host, model string
	resolution  string
	withVideo   bool
	bounds      videoRelaySecondsRange
}

func (s videoStatsSegment) matches(c VideoModelCombination) bool {
	if s.resolution != c.Resolution || s.withVideo != (c.References.MinVideos > 0) {
		return false
	}
	if len(c.Seconds.Values) == 0 {
		return c.Seconds.Min <= s.bounds.max && c.Seconds.Max >= s.bounds.min
	}
	return slices.ContainsFunc(c.Seconds.Values, func(seconds int) bool {
		return seconds >= s.bounds.min && seconds <= s.bounds.max
	})
}

type VideoStatsMatch struct {
	Total       int       `json:"total"`
	Matched     int       `json:"matched"`
	CollectedAt time.Time `json:"collected_at"`
}

func applyBuiltinVideoStats(rows []VideoModelCombination, segments []videoStatsSegment, sites map[string]videoStatsResult, now time.Time, matches map[string]VideoStatsMatch) {
	if len(segments) == 0 {
		return
	}
	var modelMatches map[string]bool
	for i := range rows {
		host, model := videoStatsCombinationSource(rows[i], segments)
		if _, tracked := matches[host]; tracked && !modelMatches[host] {
			if modelMatches == nil {
				modelMatches = make(map[string]bool)
			}
			modelMatches[host] = false
		}
		result := sites[host]
		sample, ok := result.models[model]
		if !ok {
			continue
		}
		record := VideoSuccessRecord{
			Kind: "output", Scope: "model", Start: result.at.Add(-7 * 24 * time.Hour), End: result.at,
			UpdatedAt: result.at, ExpiresAt: result.expires,
			Successes: sample.Successes, Requests: sample.Requests, Percent: sample.Percent,
		}
		if display := record.display("model", now); display != nil {
			display.Source = "feed"
			if sample.Percent != nil {
				display.Kind = "success"
			}
			rows[i].UpstreamSuccess = display
			if _, tracked := modelMatches[host]; tracked {
				modelMatches[host] = true
			}
		}
	}
	for host, matched := range modelMatches {
		total := matches[host]
		total.Total++
		if matched {
			total.Matched++
		}
		matches[host] = total
	}
}

// A price row may combine multiple routes or several discrete durations.
func videoStatsCombinationSource(row VideoModelCombination, segments []videoStatsSegment) (host, model string) {
	for _, segment := range segments {
		if !segment.matches(row) {
			continue
		}
		if segment.host == "" || model != "" && (host != segment.host || model != segment.model) {
			return "", ""
		}
		host, model = segment.host, segment.model
	}
	return host, model
}

func hideVideoSuccessCounts(rows []VideoModelCombination) {
	for i := range rows {
		if value := rows[i].UpstreamSuccess; value != nil && value.Requests != nil {
			display := *value
			display.Successes, display.Requests = nil, nil
			rows[i].UpstreamSuccess = &display
		}
	}
}
