package service

import "time"

const (
	UpstreamBillingScheduleTwiceDaily = "twice_daily"
	UpstreamBillingScheduleInterval   = "interval"
)

type upstreamProbeSchedule struct {
	intervalMinutes int
	fixed           bool
	loc             *time.Location
}

func (s *UpstreamBillingProbeService) schedule(settings *UpstreamBillingProbeSettings) upstreamProbeSchedule {
	loc := time.Local
	if s.settingService != nil && s.settingService.cfg != nil && s.settingService.cfg.Timezone != "" {
		if parsed, err := time.LoadLocation(s.settingService.cfg.Timezone); err == nil && parsed != nil {
			loc = parsed
		}
	}
	return upstreamProbeSchedule{intervalMinutes: settings.IntervalMinutes, fixed: settings.ScheduleMode == UpstreamBillingScheduleTwiceDaily, loc: loc}
}

// cutoff identifies the latest local round, not a rolling timer from the last attempt.
func (p upstreamProbeSchedule) cutoff(now time.Time) time.Time {
	if !p.fixed {
		return now
	}
	local := now.In(p.loc)
	y, m, d := local.Date()
	switch {
	case local.Hour() >= 18:
		return time.Date(y, m, d, 18, 0, 0, 0, p.loc)
	case local.Hour() >= 6:
		return time.Date(y, m, d, 6, 0, 0, 0, p.loc)
	default:
		return time.Date(y, m, d-1, 18, 0, 0, 0, p.loc)
	}
}

func (p upstreamProbeSchedule) following(slot time.Time, days int) time.Time {
	local := slot.In(p.loc)
	y, m, d := local.Date()
	if days > 0 {
		return time.Date(y, m, d+days, local.Hour(), 0, 0, 0, p.loc)
	}
	if local.Hour() == 6 {
		return time.Date(y, m, d, 18, 0, 0, 0, p.loc)
	}
	return time.Date(y, m, d+1, 6, 0, 0, 0, p.loc)
}

func (p upstreamProbeSchedule) next(now time.Time, unsupported bool, retry time.Duration) time.Time {
	if !p.fixed {
		if unsupported {
			return now.Add(unsupportedProbeDelay(p.intervalMinutes, retry))
		}
		return now.Add(nextProbeDelay(p.intervalMinutes, retry))
	}
	slot := p.cutoff(now)
	next := p.following(slot, 0)
	if unsupported {
		next = p.following(slot, 1)
	}
	if retry > upstreamBillingProbeMaxDelay {
		retry = upstreamBillingProbeMaxDelay
	}
	notBefore := now.Add(retry)
	for next.Before(notBefore) {
		next = p.following(next, 0)
	}
	return next.UTC()
}

func probeAccountDue(account *Account, cutoff time.Time, fixed bool) bool {
	if !isUpstreamBillingProbeAccount(account) || !account.IsActive() || !upstreamBillingProbeEnabled(account) {
		return false
	}
	if group := upstreamNewAPIGroupPtr(account); group != nil && *group == "" {
		return false
	}
	if fixed && account.CreatedAt.After(cutoff) {
		return false
	}
	snapshot := decodeUpstreamBillingProbeSnapshot(account.Extra)
	return snapshot == nil || snapshot.NextProbeAt.IsZero() || !cutoff.Before(snapshot.NextProbeAt)
}

// Pending is an eligibility marker, not a fictitious attempt or rate.
func NewPendingUpstreamBillingProbe(now time.Time) map[string]any {
	return map[string]any{"status": UpstreamBillingProbeStatusPending, "next_probe_at": now.UTC().Format(time.RFC3339Nano)}
}

// HasRecognizedUpstreamBillingProbeSnapshot is shared with the locked edit path.
func HasRecognizedUpstreamBillingProbeSnapshot(extra map[string]any) bool {
	return decodeUpstreamBillingProbeSnapshot(extra) != nil
}
