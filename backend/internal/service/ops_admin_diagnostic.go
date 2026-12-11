package service

import (
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"syscall"
)

const OpsAdminDiagnosticMaxBytes = 256

// OpsAdminDiagnostic is a snapshot of already-computed terminal failure facts.
// It is deliberately not embedded in OpsErrorLogDetail or user DTOs.
type OpsAdminDiagnostic struct {
	Kind     string           `json:"kind"`
	Pool     *int64           `json:"pool,omitempty"`
	Filtered map[string]int64 `json:"filtered,omitempty"`
	Partial  bool             `json:"partial,omitempty"`
}

var opsAdminFilterReasons = [...]string{
	"excluded", "runtime_blocked", "model_not_supported", "not_schedulable",
	"model_rate_limited", "capability_mismatch", "transport_incompatible",
	"compact_unsupported", "ineligible", "auto_upstream_cooldown",
	"shadow_parent_unhealthy", "proxy_stream_quarantined", "quota_auto_pause",
	"quota_auto_pause_5h", "quota_auto_pause_7d", "platform_mismatch",
	"channel_restricted", "channel_upstream_restricted",
}

func validOpsAdminReason(key string) bool {
	for _, reason := range opsAdminFilterReasons {
		if key == reason {
			return true
		}
	}
	return false
}

// Encode an independent, bounded JSON value. Never truncate JSON bytes or retain
// a raw error string. Counts come only from the existing scheduler summary.
func encodeOpsAdminDiagnostic(d OpsAdminDiagnostic) string {
	if d.Kind != "routing_selection" {
		switch d.Kind {
		case "stream_missing_terminal", "stream_eof", "stream_reset":
			body, _ := json.Marshal(OpsAdminDiagnostic{Kind: d.Kind})
			return string(body)
		default:
			return ""
		}
	}
	if d.Pool == nil || *d.Pool < 0 {
		return ""
	}
	out := OpsAdminDiagnostic{Kind: d.Kind, Pool: d.Pool, Partial: d.Partial}
	for key, count := range d.Filtered {
		if !validOpsAdminReason(key) || count < 0 {
			out.Partial = true
		}
	}
	for _, key := range opsAdminFilterReasons {
		count, ok := d.Filtered[key]
		if !ok || count < 0 {
			continue
		}
		if out.Filtered == nil {
			out.Filtered = make(map[string]int64)
		}
		out.Filtered[key] = count
		// Reserve room for the partial marker even if this is the last key.
		check := out
		check.Partial = true
		raw, _ := json.Marshal(check)
		if len(raw) > OpsAdminDiagnosticMaxBytes {
			delete(out.Filtered, key)
			out.Partial = true
			break
		}
	}
	raw, err := json.Marshal(out)
	if err != nil || len(raw) > OpsAdminDiagnosticMaxBytes {
		return ""
	}
	return string(raw)
}

// DecodeOpsAdminDiagnostic accepts only the administrator-specific bounded schema.
// Corrupt/old values are ignored, not an error loading the original detail.
func DecodeOpsAdminDiagnostic(raw string) *OpsAdminDiagnostic {
	if len(raw) == 0 || len(raw) > OpsAdminDiagnosticMaxBytes {
		return nil
	}
	var d OpsAdminDiagnostic
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&d); err != nil {
		return nil
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return nil
	}
	switch d.Kind {
	case "routing_selection":
		if d.Pool == nil || *d.Pool < 0 {
			return nil
		}
		for k, v := range d.Filtered {
			if !validOpsAdminReason(k) || v < 0 {
				return nil
			}
		}
	case "stream_missing_terminal", "stream_eof", "stream_reset":
		if d.Pool != nil || len(d.Filtered) != 0 || d.Partial {
			return nil
		}
	default:
		return nil
	}
	return &d
}

func NormalizeOpsAdminDiagnostic(raw string) string {
	d := DecodeOpsAdminDiagnostic(raw)
	if d == nil {
		return ""
	}
	return encodeOpsAdminDiagnostic(*d)
}

// OpsAdminRoutingDiagnostic parses the trusted summary separately from the
// rendered error (which includes the untrusted requested model).
func OpsAdminRoutingDiagnostic(err error) string {
	var selected openAINoAvailableSelectionError
	if !errors.As(err, &selected) {
		return ""
	}
	head, tail, _ := strings.Cut(selected.details, ",")
	poolText, ok := strings.CutPrefix(strings.TrimSpace(head), "pool=")
	if !ok {
		return ""
	}
	pool, parseErr := strconv.ParseInt(poolText, 10, 64)
	if parseErr != nil || pool < 0 {
		return ""
	}
	d := OpsAdminDiagnostic{Kind: "routing_selection", Pool: &pool}
	if tail = strings.TrimSpace(tail); tail != "" {
		segment, remainder, _ := strings.Cut(tail, ",")
		filtered, hasFiltered := strings.CutPrefix(strings.TrimSpace(segment), "filtered:")
		if !hasFiltered {
			d.Partial = true
		} else {
			d.Filtered = make(map[string]int64)
			for _, token := range strings.Fields(filtered) {
				key, value, found := strings.Cut(token, "=")
				n, e := strconv.ParseInt(value, 10, 64)
				if !found || e != nil || n < 0 || !validOpsAdminReason(key) {
					d.Partial = true
					continue
				}
				if _, duplicate := d.Filtered[key]; duplicate {
					d.Partial = true
					continue
				}
				d.Filtered[key] = n
			}
			d.Partial = d.Partial || strings.TrimSpace(remainder) != ""
		}
	}
	return encodeOpsAdminDiagnostic(d)
}

// OpsAdminForwardDiagnostic describes the known terminal fallback error only.
// Raw transport errors may contain addresses; they are never persisted here.
func OpsAdminForwardDiagnostic(err error) string {
	switch {
	case err == nil:
		return ""
	case err.Error() == "stream usage incomplete: missing terminal event":
		return encodeOpsAdminDiagnostic(OpsAdminDiagnostic{Kind: "stream_missing_terminal"})
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return encodeOpsAdminDiagnostic(OpsAdminDiagnostic{Kind: "stream_eof"})
	case errors.Is(err, syscall.ECONNRESET):
		return encodeOpsAdminDiagnostic(OpsAdminDiagnostic{Kind: "stream_reset"})
	default:
		return ""
	}
}
