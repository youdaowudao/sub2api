// Package videostats parses model summaries from video statistics sites.
package videostats

import (
	"encoding/json"
	"errors"
)

const SummaryPath = "/api/perf-metrics/summary?hours=168"

type Result struct {
	Successes *int
	Requests  *int
	Percent   *float64
}

var ErrNoResults = errors.New("no usable statistics")

func ParseSummary(raw []byte, counts bool) (map[string]Result, error) {
	var summary struct {
		Success bool
		Data    struct{ Models []json.RawMessage }
	}
	if err := json.Unmarshal(raw, &summary); err != nil {
		return nil, err
	}
	if !summary.Success || summary.Data.Models == nil {
		return nil, errors.New("invalid statistics summary")
	}
	results := make(map[string]Result)
	seen := make(map[string]bool)
	for _, item := range summary.Data.Models {
		var name struct {
			Model string `json:"model_name"`
		}
		if json.Unmarshal(item, &name) != nil || name.Model == "" {
			continue
		}
		if seen[name.Model] {
			delete(results, name.Model)
			continue
		}
		seen[name.Model] = true
		if result, ok := parseResult(item, counts); ok {
			results[name.Model] = result
		}
	}
	if len(results) == 0 {
		return nil, ErrNoResults
	}
	return results, nil
}

func parseResult(raw json.RawMessage, counts bool) (Result, bool) {
	if counts {
		var fields struct {
			Successes *int `json:"success_count"`
			Requests  *int `json:"request_count"`
		}
		if json.Unmarshal(raw, &fields) != nil || fields.Successes == nil || fields.Requests == nil ||
			*fields.Requests <= 0 || *fields.Successes < 0 || *fields.Successes > *fields.Requests {
			return Result{}, false
		}
		return Result{Successes: fields.Successes, Requests: fields.Requests}, true
	}
	var fields struct {
		Percent *float64 `json:"success_rate"`
	}
	if json.Unmarshal(raw, &fields) != nil || fields.Percent == nil || *fields.Percent < 0 || *fields.Percent > 100 {
		return Result{}, false
	}
	return Result{Percent: fields.Percent}, true
}
