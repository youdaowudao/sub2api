//go:build !red_old

package openaivideo

import (
	"strings"
	"testing"
)

func TestRewriteReferenceFileIDAndFileNameContext(t *testing.T) {
	ctx := WithFileWithName(t.Context(), "file-local01", "../clips/demo.mp4", []byte("mp4-bytes"))
	if got := FileID(ctx); got != "file-local01" {
		t.Fatalf("FileID = %q, want file-local01", got)
	}
	if got := FileName(ctx); got != "demo.mp4" {
		t.Fatalf("FileName = %q, want demo.mp4", got)
	}
	if got := FileName(WithFile(t.Context(), "file-local02", []byte("mp4-bytes"))); got != "video.mp4" {
		t.Fatalf("default FileName = %q, want video.mp4", got)
	}

	raw := []byte(`{"model":"gpt-5.4","instructions":"check clip","tools":[{"type":"video_read","execution":"server"}],"input":[{"role":"user","content":[{"type":"input_text","text":"Describe it"},{"type":"input_video_reference","execution":"server","\u0066ile_id":"file-local01","extra_tag":"keep"}]}]}`)
	rewritten, err := RewriteReferenceFileID(raw, "file-local01", "file-upstream99")
	if err != nil {
		t.Fatalf("RewriteReferenceFileID error: %v", err)
	}
	id, matched, refErr := Reference(rewritten)
	if !matched || refErr != nil || id != "file-upstream99" {
		t.Fatalf("Reference(rewritten) = (%q, %v, %v), want (file-upstream99, true, nil)", id, matched, refErr)
	}
	if !strings.Contains(string(rewritten), `"extra_tag":"keep"`) {
		t.Fatalf("expected extra_tag preserved, got %s", string(rewritten))
	}
	if strings.Contains(string(rewritten), "file-local01") {
		t.Fatalf("stale local file_id remained in rewritten payload: %s", string(rewritten))
	}

	if _, err := RewriteReferenceFileID(raw, "file-wrong", "file-upstream99"); err == nil {
		t.Fatal("expected error when expectedFileID does not match")
	}
	if _, err := RewriteReferenceFileID(raw, "file-local01", "   "); err == nil {
		t.Fatal("expected error when upstreamFileID is blank")
	}
}
