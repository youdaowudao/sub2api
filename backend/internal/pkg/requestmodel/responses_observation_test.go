//go:build unit && !red_old

package requestmodel

import (
	"strings"
	"testing"
)

func TestResponsesInputObservationUsesConflictScan(t *testing.T) {
	body := []byte(`{"previous_response_id":"resp_fixture","input":[{"content":[{"image_url":"data:image/png;base64,AAAA","type":"input_image"},{"type":"input_image","image_url":"https://example.invalid/image"}],"type":"message"},{"type":"custom_tool_call_output","output":[{"type":"image","source":{"data":"BBBB"}}]},{"type":"compaction","encrypted_content":"ignore"},{"type":"function_call","arguments":{"type":"input_image","image_url":"data:ignored"}}]}`)
	f, c, got, err := InspectResponsesInput("application/json", body, nil)
	if f != "" || c || err != nil || got == nil || got.InputItems != 4 || got.InputImages != 3 || got.InlineImages == nil || *got.InlineImages != 2 || *got.InlineImageBytes != int64(len("data:image/png;base64,AAAA")+4) || *got.MaxInlineImageBytes != int64(len("data:image/png;base64,AAAA")) || !got.HasPreviousResponse || !got.HasCompactionItem {
		t.Fatalf("field=%q conflict=%v summary=%+v err=%v", f, c, got, err)
	}
	_, conflict, summary, err := InspectResponsesInput("application/json", []byte(`{"input":[],"input":[]}`), nil)
	if !conflict || summary != nil || err != nil {
		t.Fatalf("expected existing duplicate rejection, got %v %+v %v", conflict, summary, err)
	}
}

func TestResponsesImageAliasPriority(t *testing.T) {
	for _, tc := range []struct {
		raw    string
		inline int64
	}{
		{`{"type":"input_image","source":{"url":{"url":"data:image/png;base64,AAAA"}}}`, 1},
		{`{"type":"image","image_url":{"url":"https://example.invalid","image_url":"data:image/png;base64,AAAA"}}`, 0},
		{`{"type":"image","image_url":{"image_url":"data:image/png;base64,AAAA","url":"https://example.invalid"}}`, 0},
	} {
		_, conflict, v, err := InspectResponsesInput("application/json", []byte(`{"input":[`+tc.raw+`]}`), nil)
		if conflict || err != nil || v == nil || v.InputImages != 1 || v.InlineImages == nil || *v.InlineImages != tc.inline {
			t.Fatalf("%s: %+v %v", tc.raw, v, err)
		}
	}
}

func BenchmarkResponsesObservationScan(b *testing.B) {
	for _, fixture := range []struct {
		name string
		body []byte
	}{
		{"text", []byte(`{"input":"ordinary text","model":"gpt-5.1"}`)},
		{"inline_1MiB", []byte(`{"input":[{"type":"input_image","image_url":"data:image/png;base64,` + strings.Repeat("A", 1<<20) + `"}],"model":"gpt-5.1"}`)},
		{"inline_8MiB", []byte(`{"input":[{"type":"input_image","image_url":"data:image/png;base64,` + strings.Repeat("A", 8<<20) + `"}],"model":"gpt-5.1"}`)},
		{"escaped_1MiB", []byte(`{"input":[{"type":"input_image","image_url":"data:image/png;base64,` + strings.Repeat(`A\u0041`, (1<<20)/7) + `"}],"model":"gpt-5.1"}`)},
	} {
		b.Run(fixture.name+"/off", func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(fixture.body)))
			for i := 0; i < b.N; i++ {
				ConflictingField("application/json", fixture.body)
			}
		})
		b.Run(fixture.name+"/on", func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(fixture.body)))
			for i := 0; i < b.N; i++ {
				_, conflict, v, err := InspectResponsesInput("application/json", fixture.body, nil)
				if conflict || v == nil || err != nil {
					b.Fatal(conflict, v, err)
				}
			}
		})
	}
}

func TestResponsesSummaryDoesNotRetainScannerScratch(t *testing.T) {
	scanner := responsesScan{totals: imageTotals{images: 4, inline: 3, size: 100, largest: 50}}
	result := scanner.finish()
	scanner.totals = imageTotals{}
	scanner.result.InputImages = 0
	if result.InputImages != 4 || *result.InlineImages != 3 || *result.InlineImageBytes != 100 || *result.MaxInlineImageBytes != 50 {
		t.Fatalf("summary changed after scratch reuse: %+v", result)
	}
}
