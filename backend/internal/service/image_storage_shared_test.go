//go:build unit && !red_old && (linux || darwin || freebsd || netbsd || openbsd)

package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestSupervisedLocalImageCapacityBindingsAndPeerCleanup(t *testing.T) {
	t.Setenv("SUB2API_WORKER", "1")
	ctx := context.Background()
	data := localTestPNG(t)
	first, second, third := filepath.Join(t.TempDir(), "first"), filepath.Join(t.TempDir(), "second"), filepath.Join(t.TempDir(), "third")
	repo := newStubSettingRepo()
	cfg := config.ImageStorageConfig{LocalMaxBytes: int64(len(data))}
	blue := NewImageStorageSettingService(repo, nil, nil, nil, cfg)
	green := NewImageStorageSettingService(repo, nil, nil, nil, cfg)
	t.Cleanup(blue.StopLocalStorage)
	t.Cleanup(green.StopLocalStorage)
	require.NoError(t, saveLocalImageSettings(t, blue, first, "https://old-api.example.test", true))
	// Both workers accept a task before any bytes are written. A subsequent
	// switch twice must retain the first binding even though its root is empty.
	blueStore, greenStore := &imageTaskMemoryStore{}, &imageTaskMemoryStore{}
	blueTasks := ProvideImageTaskService(blueStore, blue, nil)
	greenTasks := ProvideImageTaskService(greenStore, green, nil)
	blueBinding, err := blueTasks.ResolveForSubmit(ctx)
	require.NoError(t, err)
	defer blueBinding.Release()
	owner := ImageTaskOwner{UserID: 1, APIKeyID: 1}
	blueTask, err := blueTasks.CreateBound(ctx, owner, blueBinding)
	require.NoError(t, err)
	require.NoError(t, saveLocalImageSettings(t, green, second, "https://new-api.example.test", false))
	require.NoError(t, saveLocalImageSettings(t, green, third, "https://third-api.example.test", false))
	greenBinding, err := greenTasks.ResolveForSubmit(ctx)
	require.NoError(t, err)
	defer greenBinding.Release()
	require.Equal(t, third, greenBinding.uploader.localStore.root)
	greenTask, err := greenTasks.CreateBound(ctx, owner, greenBinding)
	require.NoError(t, err)
	raw := localTestResult(t, data)
	// First finish through the old captured directory despite the later config.
	require.NoError(t, blueTasks.CompleteBound(ctx, blueTask.ID, http.StatusOK, raw, blueBinding))
	blueBinding.Release()
	require.Equal(t, ImageTaskStatusCompleted, blueStore.task.Status)
	require.NoError(t, greenTasks.CompleteBound(ctx, greenTask.ID, http.StatusOK, raw, greenBinding))
	greenBinding.Release()
	require.Equal(t, ImageTaskStatusFailed, greenStore.task.Status, "a peer cannot exceed the global capacity using a second directory")
	require.FileExists(t, filepath.Join(first, blueTask.ID, "0.png"))
	require.NoFileExists(t, filepath.Join(third, greenTask.ID, "0.png"))
	_, err = greenTasks.ResolveForSubmit(ctx)
	require.ErrorIs(t, err, ErrImageTaskUnavailable)
	view, err := blueTasks.Get(ctx, owner, blueTask.ID)
	require.NoError(t, err)
	link, err := url.Parse(view.ImageURL)
	require.NoError(t, err)
	require.Equal(t, "old-api.example.test", link.Host)
	peerDownloads := ProvideImageTaskService(blueStore, green, nil)
	download, err := peerDownloads.OpenLocalResult(ctx, blueTask.ID, "0", link.Query().Get("token"))
	require.NoError(t, err)
	actual, err := io.ReadAll(download.Reader)
	require.NoError(t, err)
	require.NoError(t, download.Reader.Close())
	require.Equal(t, data, actual)
	expired := time.Now().Add(-2 * time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(first, blueTask.ID), expired, expired))
	// The other worker's actual inventory must discover and remove late files.
	green.imageDirectoryRound(ctx)
	require.NoDirExists(t, filepath.Join(first, blueTask.ID))
	binding, err := greenTasks.ResolveForSubmit(ctx)
	require.NoError(t, err)
	defer binding.Release()
	writer := &localImageWriter{store: binding.uploader.localStore, id: "imgtask_11111111111111111111111111111111"}
	_, err = writer.Save(ctx, "", "", data)
	require.NoError(t, err)
	defer writer.end()
	taskDir := filepath.Join(third, writer.id)
	require.NoError(t, os.Chtimes(taskDir, expired, expired))
	blue.imageDirectoryRound(ctx)
	require.FileExists(t, filepath.Join(taskDir, "0.png"), "the active task lock survives between upstream images")
	writer.end()
	blue.imageDirectoryRound(ctx)
	require.NoDirExists(t, taskDir)
}

func TestSupervisedLocalImageCrashReleasesKernelLocks(t *testing.T) {
	const childEnv = "SUB2API_TEST_LOCAL_IMAGE_CRASH_ROOT"
	if root := os.Getenv(childEnv); root != "" {
		lock, err := lockSharedImageStorage(context.Background())
		require.NoError(t, err)
		require.NotNil(t, lock)
		task := filepath.Join(root, "imgtask_44444444444444444444444444444444")
		require.NoError(t, os.Mkdir(task, 0700))
		taskLock, err := lockLocalImageDirectory(context.Background(), task, nil, true, false)
		require.NoError(t, err)
		require.NotNil(t, taskLock)
		require.NoError(t, os.WriteFile(filepath.Join(task, ".image-123"), []byte("partial"), 0600))
		runtime.KeepAlive(lock)
		runtime.KeepAlive(taskLock)
		os.Exit(0) // no defers: model a process exiting with both locks and a partial file
	}
	root := filepath.Join(t.TempDir(), "images")
	require.NoError(t, os.Mkdir(root, 0700))
	exe, err := os.Executable()
	require.NoError(t, err)
	cmd := exec.Command(exe, "-test.run=^TestSupervisedLocalImageCrashReleasesKernelLocks$")
	cmd.Env = append(os.Environ(), childEnv+"="+root)
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, string(output))
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	lock, err := lockSharedImageStorage(ctx)
	require.NoError(t, err)
	defer func() { _ = lock.Close() }()
	store, err := openLocalImageStore(root, 100, false)
	require.NoError(t, err)
	require.Equal(t, int64(7), store.used)
	task := filepath.Join(root, "imgtask_44444444444444444444444444444444")
	expired := time.Now().Add(-2 * time.Hour)
	require.NoError(t, os.Chtimes(task, expired, expired))
	store.cleanupShared(ctx, time.Now())
	require.NoDirExists(t, task)
}

func TestSupervisedLocalImageDirectoryLocksAndExpiryRestore(t *testing.T) {
	root := t.TempDir()
	info, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	a, err := lockLocalImageDirectory(context.Background(), root, info, false, true)
	if err != nil {
		t.Fatal(err)
	}
	b, err := lockLocalImageDirectory(context.Background(), root, info, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if c, err := lockLocalImageDirectory(context.Background(), root, info, true, false); c != nil || err != nil {
		t.Fatalf("exclusive lock while shared locks held: %v %v", c, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if c, err := lockLocalImageDirectory(ctx, root, info, true, true); c != nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancelled lock: %v %v", c, err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if c, err := lockLocalImageDirectory(context.Background(), root, info, true, false); c != nil || err != nil {
		t.Fatalf("exclusive lock while one holder remains: %v %v", c, err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	c, err := lockLocalImageDirectory(context.Background(), root, info, true, false)
	if err != nil || c == nil {
		t.Fatalf("exclusive lock after releasing holders: %v %v", c, err)
	}
	at := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	if err := restoreLockedImageDirectoryTime(c, at); err != nil {
		t.Fatal(err)
	}
	restored, err := os.Stat(root)
	if err != nil || !restored.ModTime().Equal(at) {
		t.Fatalf("restore mtime: %v %v", restored, err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestSupervisedImageCachedRootCannotOverlapNewPeerDirectory(t *testing.T) {
	t.Setenv("SUB2API_WORKER", "1")
	ctx := context.Background()
	repo := newStubSettingRepo()
	cfg := config.ImageStorageConfig{LocalMaxBytes: 1 << 20}
	blue := NewImageStorageSettingService(repo, nil, nil, nil, cfg)
	green := NewImageStorageSettingService(repo, nil, nil, nil, cfg)
	t.Cleanup(blue.StopLocalStorage)
	t.Cleanup(green.StopLocalStorage)
	root := filepath.Join(t.TempDir(), "root")
	child := filepath.Join(root, "child")
	second := filepath.Join(t.TempDir(), "second")
	third := filepath.Join(t.TempDir(), "third")
	require.NoError(t, saveLocalImageSettings(t, blue, root, "https://api.example.test", true))
	blue.StopLocalStorage() // retain the old verified store, without peer polling
	require.NoError(t, saveLocalImageSettings(t, green, second, "https://api.example.test", false))
	require.NoError(t, saveLocalImageSettings(t, green, third, "https://api.example.test", false))
	require.NoError(t, saveLocalImageSettings(t, green, child, "https://api.example.test", false))
	require.Contains(t, blue.directories, localImageDirectoryID(root))
	require.ErrorContains(t, saveLocalImageSettings(t, blue, root, "https://api.example.test", false), "outside the current and previous image directories")
	binding, err := green.ResolveSubmission(ctx)
	require.NoError(t, err)
	defer binding.Release()
	require.Equal(t, child, binding.uploader.localStore.root)
}
