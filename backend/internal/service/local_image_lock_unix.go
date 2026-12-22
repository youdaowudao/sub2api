//go:build linux || darwin || freebsd || netbsd || openbsd

package service

import (
	"context"
	"errors"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

func localImageSharedWorkersEnabled() bool { return os.Getenv("SUB2API_WORKER") == "1" }

func restoreLockedImageDirectoryTime(file *os.File, at time.Time) error {
	stamp := unix.NsecToTimeval(at.UnixNano())
	return unix.Futimes(int(file.Fd()), []unix.Timeval{stamp, stamp})
}

// Each acquisition opens its own file description: flock is shared by all
// inherited workers but released automatically when the holder exits.
func lockLocalImageDirectory(ctx context.Context, path string, expected os.FileInfo, exclusive, wait bool) (*os.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.IsDir() || (expected != nil && !os.SameFile(info, expected)) {
		_ = f.Close()
		return nil, errLocalImageUnavailable
	}
	mode := unix.LOCK_SH
	if exclusive {
		mode = unix.LOCK_EX
	}
	for {
		if err = ctx.Err(); err != nil {
			_ = f.Close()
			return nil, err
		}
		err = unix.Flock(int(f.Fd()), mode|unix.LOCK_NB)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EAGAIN) {
			_ = f.Close()
			return nil, err
		}
		if !wait {
			_ = f.Close()
			return nil, nil
		}
		timer := time.NewTimer(10 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			_ = f.Close()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}
