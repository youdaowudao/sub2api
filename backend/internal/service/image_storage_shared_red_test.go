//go:build unit && (linux || darwin || freebsd || netbsd || openbsd)

package service

import (
	"bytes"
	"context"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestSupervisedLocalImageConcurrentActualReservations(t *testing.T) {
	t.Setenv("SUB2API_WORKER", "1")
	ctx := context.Background()
	var dataBuffer bytes.Buffer
	require.NoError(t, png.Encode(&dataBuffer, image.NewRGBA(image.Rect(0, 0, 8, 8))))
	data := dataBuffer.Bytes()
	root := filepath.Join(t.TempDir(), "images")
	repo := newStubSettingRepo()
	cfg := config.ImageStorageConfig{Enabled: true, LocalDir: root, LocalBaseURL: "https://api.example.test", LocalMaxBytes: int64(len(data))}
	blue := NewImageStorageSettingService(repo, nil, nil, nil, cfg)
	green := NewImageStorageSettingService(repo, nil, nil, nil, cfg)
	blue.imageDirectoryRound(ctx)
	green.imageDirectoryRound(ctx)
	b1, err := blue.ResolveSubmission()
	require.NoError(t, err)
	defer b1.Release()
	b2, err := green.ResolveSubmission()
	require.NoError(t, err)
	defer b2.Release()
	results := make(chan error, 2)
	start := make(chan struct{})
	for _, w := range []*localImageWriter{{store: b1.uploader.localStore, id: "imgtask_22222222222222222222222222222222"}, {store: b2.uploader.localStore, id: "imgtask_33333333333333333333333333333333"}} {
		go func() { <-start; _, err := w.Save(ctx, "", "", data); w.end(); results <- err }()
	}
	close(start)
	successes := 0
	for range 2 {
		if err := <-results; err == nil {
			successes++
		} else {
			require.ErrorIs(t, err, errLocalImageUnavailable)
		}
	}
	require.Equal(t, 1, successes)
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	require.Len(t, entries, 1)
}
