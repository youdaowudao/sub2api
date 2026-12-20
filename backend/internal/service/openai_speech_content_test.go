//go:build !red_old

package service

import (
	"os"
	"testing"
)

func TestSpeechFramedAudioTakesPrecedenceOverAmbiguousPCM(t *testing.T) {
	m4a, err := os.ReadFile("testdata/media-original/m4a.m4a")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		header, want string
		data         []byte
	}{
		{"audio/pcm", "audio/pcm", []byte{'I', 'D', '3', 0, 0, 0}},
		{"application/octet-stream", "audio/pcm", []byte{'I', 'D', '3', 0, 0, 0}},
		{"application/octet-stream", "audio/wav", makeTestWAV()},
		{"audio/pcm", "audio/x-m4a", m4a},
		{"audio/pcm", "", []byte("<html>error</html>")},
		{"application/octet-stream", "", []byte(`{"error":1}`)},
	} {
		got := detectedOpenAISpeechAudio("pcm", tc.header, tc.data)
		if got != tc.want {
			t.Errorf("PCM request with %s: got %q want %q", tc.header, got, tc.want)
		}
	}
}
