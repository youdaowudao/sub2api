//go:build unit && !red_old

package requestmodel

import (
	"strings"
	"testing"
)

func TestBlockedWSModelCandidateMatchesExistingCandidates(t *testing.T) {
	for _, body := range []string{
		`{"model":"good","input":[{"type":"input_image","image_url":"data:image/png;base64,abc"}],"MODEL":"bad"}`,
		`{"session":{"model":"bad"},"model":"good"}`,
		`{"model":" ","s\u0065ssion":{"mOdEl":" b\u0061d "}}`,
		`{"model":12,"session":{"model":"bad"},"other":"\u0061"}`,
		`{"session":{"model":"good"},"SESSION":{"model":"bad"}}`,
		`{"input":[{"model":"bad"}],"unrelated":"bad"}`,
	} {
		allowed := func(m string) bool { return strings.EqualFold(m, "good") }
		var want string
		for _, model := range FromBodyCandidates("", "application/json", []byte(body)) {
			if !allowed(model) {
				want = model
				break
			}
		}
		got, err := BlockedWSModelCandidate([]byte(body), allowed, nil)
		if err != nil || got != want {
			t.Fatalf("%s: got %q, %v, want %q", body, got, err, want)
		}
	}
}
