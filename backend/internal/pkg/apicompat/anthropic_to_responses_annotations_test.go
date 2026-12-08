//go:build !red_old

package apicompat

import "testing"

func TestAnthropicEventToResponses_AppendTextAnnotationsAfterTextBlockStop(t *testing.T) {
	state := NewAnthropicEventToResponsesState()
	state.Model = "gemini-4-hydrogen"

	var events []ResponsesStreamEvent
	feed := func(evt *AnthropicStreamEvent) {
		events = append(events, AnthropicEventToResponsesEvents(evt, state)...)
	}

	idx := 0
	feed(&AnthropicStreamEvent{Type: "message_start", Message: &AnthropicResponse{ID: "msg_ann_1"}})
	feed(&AnthropicStreamEvent{Type: "content_block_start", Index: &idx, ContentBlock: &AnthropicContentBlock{Type: "text"}})
	feed(&AnthropicStreamEvent{Type: "content_block_delta", Index: &idx, Delta: &AnthropicDelta{Type: "text_delta", Text: "Go 1.26"}})
	feed(&AnthropicStreamEvent{Type: "content_block_stop", Index: &idx})

	// Message item is still open, but the text part already closed (ContentIndex incremented to 1).
	// AppendTextAnnotations must attach to CurrentContent[0] rather than emitting content_index=1.
	annEvents := state.AppendTextAnnotations([]ResponsesAnnotation{{
		Type:       "url_citation",
		URL:        "https://go.dev/",
		Title:      "Go",
		StartIndex: 0,
		EndIndex:   7,
	}})
	events = append(events, annEvents...)
	feed(&AnthropicStreamEvent{Type: "message_stop"})

	if len(annEvents) != 1 {
		t.Fatalf("expected 1 annotation event, got %d", len(annEvents))
	}
	if annEvents[0].ContentIndex != 0 {
		t.Fatalf("annotation.added content_index = %d, want 0", annEvents[0].ContentIndex)
	}
	if annEvents[0].OutputIndex != 0 {
		t.Fatalf("annotation.added output_index = %d, want 0", annEvents[0].OutputIndex)
	}
	if len(state.CurrentAnnotations) != 0 {
		t.Fatalf("CurrentAnnotations was not cleared on close: %+v", state.CurrentAnnotations)
	}

	var completed *ResponsesStreamEvent
	for i := range events {
		if events[i].Type == "response.completed" {
			completed = &events[i]
		}
	}
	if completed == nil || completed.Response == nil {
		t.Fatalf("response.completed not emitted")
	}
	if len(completed.Response.Output) != 1 || len(completed.Response.Output[0].Content) != 1 {
		t.Fatalf("unexpected output shape: %+v", completed.Response.Output)
	}
	anns := completed.Response.Output[0].Content[0].Annotations
	if len(anns) != 1 || anns[0].URL != "https://go.dev/" {
		t.Fatalf("completed output annotations = %+v, want https://go.dev/", anns)
	}
}
