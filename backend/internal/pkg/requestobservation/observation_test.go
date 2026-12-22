package requestobservation

import (
	"strings"
	"testing"
)

func TestDecodeIgnoresUnknownFields(t *testing.T) {
	got := Decode(`{"client_transport":"http","body_bytes":123,"future_field":{"new":true}}`)
	if got == nil || got.ClientTransport != "http" || got.BodyBytes == nil || *got.BodyBytes != 123 {
		t.Fatalf("known observation fields lost: %+v", got)
	}
}

func TestDecodeRejectsInvalidObservation(t *testing.T) {
	for _, raw := range []string{
		`{"client_transport":"http","body_bytes":"123"}`,
		`{"client_transport":"other"}`,
		`{"client_transport":"ws","future_field":"` + strings.Repeat("x", 4096) + `"}`,
		`{"client_transport":"http"`,
	} {
		if Decode(raw) != nil {
			t.Error("invalid observation was accepted")
		}
	}
}
