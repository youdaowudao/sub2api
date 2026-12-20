//go:build !red_old

package service

import (
	"bufio"
	"bytes"
	"net/http"
	"os"
	"testing"
)

func TestVideoMediaTypeUsesActualCompatibleBrands(t *testing.T) {
	mp4, err := os.ReadFile("testdata/media-original/mp4.mp4")
	if err != nil {
		t.Fatal(err)
	}
	m4a, err := os.ReadFile("testdata/media-original/m4a.m4a")
	if err != nil {
		t.Fatal(err)
	}
	compatibleMP4 := append([]byte(nil), mp4...)
	copy(compatibleMP4[8:12], "newb")
	copy(m4a[8:12], "isom")
	copy(m4a[16:20], "M4A ")
	for _, tc := range []struct {
		name           string
		data           []byte
		status         int
		declared, want bool
	}{
		{"mp4", mp4, http.StatusOK, false, true},
		{"compatible mp4", compatibleMP4, http.StatusOK, false, true},
		{"audio brand", m4a, http.StatusOK, true, false},
		{"truncated full", mp4[:16], http.StatusOK, true, false},
		{"partial", mp4[:16], http.StatusPartialContent, true, true},
		{"partial unknown", mp4[:16], http.StatusPartialContent, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := bufio.NewReader(bytes.NewReader(tc.data))
			if got := checkVideoRelayMP4(reader, tc.status, int64(len(tc.data)), tc.declared); got != tc.want {
				t.Fatalf("got %t want %t", got, tc.want)
			}
		})
	}
}
