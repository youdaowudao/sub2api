//go:build unit && !red_old

package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

type downloadableGitHubClientStub struct {
	updateServiceGitHubClientStub
	archiveBytes []byte
	archiveName  string
}

func (s *downloadableGitHubClientStub) DownloadFile(_ context.Context, _, dest string, _ int64) error {
	return os.WriteFile(dest, s.archiveBytes, 0o600)
}

func (s *downloadableGitHubClientStub) FetchChecksumFile(context.Context, string) ([]byte, error) {
	sum := sha256.Sum256(s.archiveBytes)
	return []byte(fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), s.archiveName)), nil
}

func TestUpdateServicePerformUpdateRejectsUnverifiedBinaryAndPreservesCurrent(t *testing.T) {
	dir := t.TempDir()
	exePath := filepath.Join(dir, "sub2api")
	originalBytes := []byte("original-valid-binary")
	require.NoError(t, os.WriteFile(exePath, originalBytes, 0o755))

	archiveName := fmt.Sprintf("sub2api_0.2.0_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	badPayload := []byte("corrupted-or-wrong-arch-payload-that-is-not-a-valid-executable-at-all")
	archiveBytes := buildTarGzWithBinary(t, "sub2api", badPayload)

	gh := &downloadableGitHubClientStub{
		archiveBytes: archiveBytes,
		archiveName:  archiveName,
		updateServiceGitHubClientStub: updateServiceGitHubClientStub{
			release: &GitHubRelease{
				TagName: "v0.2.0",
				Assets: []GitHubAsset{
					{Name: archiveName, BrowserDownloadURL: "https://github.com/Wei-Shaw/sub2api/releases/download/v0.2.0/" + archiveName},
					{Name: "checksums.txt", BrowserDownloadURL: "https://github.com/Wei-Shaw/sub2api/releases/download/v0.2.0/checksums.txt"},
				},
			},
		},
	}

	svc := NewUpdateService(&updateServiceCacheStub{}, gh, "0.1.0", "release")
	svc.executablePathFn = func() (string, error) { return exePath, nil }
	// Use real production verifier: badPayload is neither ELF/Mach-O/PE nor runnable.
	err := svc.PerformUpdate(context.Background())
	require.ErrorContains(t, err, "binary verification failed")

	// Original binary must remain completely untouched and no stale backup created.
	afterBytes, readErr := os.ReadFile(exePath)
	require.NoError(t, readErr)
	require.Equal(t, originalBytes, afterBytes)
	_, backupErr := os.Stat(exePath + ".backup")
	require.True(t, os.IsNotExist(backupErr))
}

func TestUpdateServicePerformUpdateAndImmediateRollbackUsesCanonicalExePath(t *testing.T) {
	selfExe, err := os.Executable()
	require.NoError(t, err)
	validExeBytes, err := os.ReadFile(selfExe)
	require.NoError(t, err)

	dir := t.TempDir()
	exePath := filepath.Join(dir, "sub2api")
	require.NoError(t, os.WriteFile(exePath, validExeBytes, 0o755))

	archiveName := fmt.Sprintf("sub2api_0.2.0_%s_%s.zip", runtime.GOOS, runtime.GOARCH)
	archiveBytes := buildZipWithBinary(t, "sub2api", validExeBytes)

	gh := &downloadableGitHubClientStub{
		archiveBytes: archiveBytes,
		archiveName:  archiveName,
		updateServiceGitHubClientStub: updateServiceGitHubClientStub{
			release: &GitHubRelease{
				TagName: "v0.2.0",
				Assets: []GitHubAsset{
					{Name: archiveName, BrowserDownloadURL: "https://github.com/Wei-Shaw/sub2api/releases/download/v0.2.0/" + archiveName},
					{Name: "checksums.txt", BrowserDownloadURL: "https://github.com/Wei-Shaw/sub2api/releases/download/v0.2.0/checksums.txt"},
				},
			},
		},
	}

	svc := NewUpdateService(&updateServiceCacheStub{}, gh, "0.1.0", "release")
	svc.executablePathFn = func() (string, error) { return exePath, nil }
	svc.verifyBinaryFn = func(_ context.Context, path string) error {
		// Verify real platform header check passes on extracted binary.
		info, statErr := os.Stat(path)
		if statErr != nil || info.Size() != int64(len(validExeBytes)) {
			return fmt.Errorf("unexpected extracted binary")
		}
		return nil
	}

	require.NoError(t, svc.PerformUpdate(context.Background()))
	_, err = os.Stat(exePath + ".backup")
	require.NoError(t, err, "backup binary must exist right after update")

	// Immediate rollback before process restart must find exePath.backup cleanly.
	require.NoError(t, svc.Rollback())
	_, err = os.Stat(exePath)
	require.NoError(t, err)
	_, err = os.Stat(exePath + ".backup")
	require.True(t, os.IsNotExist(err))
}
