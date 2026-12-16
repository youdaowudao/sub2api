package videostats

import (
	"errors"
	"testing"
)

func TestParseSummarySeparatesCountsAndPercent(t *testing.T) {
	raw := []byte(`{"success":true,"data":{"models":[
 {"model_name":"Exact Model","request_count":1086,"success_count":891,"success_rate":87.52,"hourly":[]},
 {"model_name":"zero","request_count":1,"success_count":0,"success_rate":0},
 {"model_name":"percent","success_rate":76.42},
 {"model_name":"duplicate","request_count":2,"success_count":2,"success_rate":100},
 {"model_name":"duplicate","success_count":"invalid"},
 {"model_name":"invalid","request_count":0,"success_count":0}
 ]}}`)
	counts, err := ParseSummary(raw, true)
	if err != nil || len(counts) != 2 {
		t.Fatalf("expected two valid counts, got %v, %v", counts, err)
	}
	model := counts["Exact Model"]
	if *model.Successes != 891 || *model.Requests != 1086 || model.Percent != nil || *counts["zero"].Successes != 0 {
		t.Fatalf("unexpected count statistics: %v", counts)
	}
	values, err := ParseSummary(raw, false)
	if err != nil || len(values) != 3 || *values["percent"].Percent != 76.42 || values["percent"].Requests != nil {
		t.Fatalf("unexpected percentages: %v, %v", values, err)
	}
	_, err = ParseSummary([]byte(`{"success":true,"data":{"models":[]}}`), false)
	if !errors.Is(err, ErrNoResults) {
		t.Fatalf("expected empty summary, got %v", err)
	}
}
