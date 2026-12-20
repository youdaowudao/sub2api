//go:build unit

package service

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestVideoRelayDownloadValidatesPartialMP4AndHeaders(t *testing.T) {
	mp4 := []byte{0, 0, 0, 24, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 8, 8, 8, 8}
	request, err := parseVideoRelayRange("bytes=0-15")
	require.NoError(t, err)
	response := func(contentType, contentRange, encoding string, body []byte, length int64) *http.Response {
		header := http.Header{"Content-Type": []string{contentType}, "Content-Range": []string{contentRange}}
		if encoding != "" {
			header.Set("Content-Encoding", encoding)
		}
		return &http.Response{StatusCode: http.StatusPartialContent, Header: header, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: length}
	}
	ok := response("video/mp4", "bytes 0-15/32", "identity", mp4, 16)
	download, err := validateVideoRelayMedia(ok, request)
	require.NoError(t, err)
	require.Equal(t, int64(16), download.Length)
	require.Equal(t, "bytes 0-15/32", download.ContentRange)
	body, readErr := io.ReadAll(download.Reader)
	require.NoError(t, readErr)
	require.Equal(t, mp4, body)

	for name, res := range map[string]*http.Response{
		"incorrect length": response("video/mp4", "bytes 0-15/32", "", mp4, 15),
		"wrong range":      response("video/mp4", "bytes 10-25/32", "", mp4, 16),
		"out of bounds":    response("video/mp4", "bytes 0-15/15", "", mp4, 16),
		"compressed":       response("video/mp4", "bytes 0-15/32", "gzip", mp4, 16),
		"fake MP4":         response("video/mp4", "bytes 0-15/32", "", []byte("<html>fixture err"), 16),
	} {
		t.Run(name, func(t *testing.T) { _, failed := validateVideoRelayMedia(res, request); require.Error(t, failed) })
	}
	mismatch := response("application/octet-stream", "bytes 0-15/32", "", mp4, 16)
	_, err = validateVideoRelayMedia(mismatch, request)
	require.Error(t, err)
	fullTypeBox := append(append([]byte(nil), mp4...), []byte("isommp42")...)
	fullRange, err := parseVideoRelayRange("bytes=0-23")
	require.NoError(t, err)
	for _, declared := range []string{"application/octet-stream", "image/png", ""} {
		mismatch := response(declared, "bytes 0-23/32", "", fullTypeBox, 24)
		_, err = validateVideoRelayMedia(mismatch, fullRange)
		require.NoError(t, err)
	}
	avif := append(append([]byte(nil), mp4...), []byte("avifmif1")...)
	_, err = validateVideoRelayMedia(response("video/mp4", "bytes 0-23/32", "", avif, 24), fullRange)
	require.Error(t, err)
	truncated := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"video/mp4"}}, Body: io.NopCloser(bytes.NewReader(mp4)), ContentLength: int64(len(mp4))}
	_, err = validateVideoRelayMedia(truncated, nil)
	require.Error(t, err)
	original, err := os.ReadFile("testdata/media-original/mp4.mp4")
	require.NoError(t, err)
	for i, payload := range [][]byte{original, append([]byte(nil), original...)} {
		if i == 1 {
			copy(payload[8:12], "newb")
		} // actual MP4-compatible brands remain.
		resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/octet-stream"}}, Body: io.NopCloser(bytes.NewReader(payload)), ContentLength: int64(len(payload))}
		got, err := validateVideoRelayMedia(resp, nil)
		require.NoError(t, err)
		body, err := io.ReadAll(got.Reader)
		require.NoError(t, err)
		require.Equal(t, payload, body)
	}
	audio, err := os.ReadFile("testdata/media-original/m4a.m4a")
	require.NoError(t, err)
	copy(audio[8:12], "isom")
	copy(audio[16:20], "M4A ")
	for _, declared := range []string{"audio/x-m4a", "application/octet-stream", "video/mp4"} {
		resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {declared}}, Body: io.NopCloser(bytes.NewReader(audio)), ContentLength: int64(len(audio))}
		_, err = validateVideoRelayMedia(resp, nil)
		require.Error(t, err)
	}
	inflated := response("video/mp4", "bytes 0-15/32", "", mp4, -1)
	inflated.Uncompressed = true
	_, err = validateVideoRelayMedia(inflated, request)
	require.Error(t, err)
	_, err = parseVideoRelayRange("bytes=0-15,20-21")
	require.Error(t, err)
}
