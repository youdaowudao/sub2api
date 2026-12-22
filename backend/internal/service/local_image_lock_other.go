//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd

package service

import (
	"context"
	"os"
	"time"
)

func localImageSharedWorkersEnabled() bool { return false }

func restoreLockedImageDirectoryTime(*os.File, time.Time) error { return errLocalImageUnavailable }

func lockLocalImageDirectory(context.Context, string, os.FileInfo, bool, bool) (*os.File, error) {
	return nil, errLocalImageUnavailable
}
