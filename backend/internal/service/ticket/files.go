package ticket

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/imagecontent"
	"github.com/google/uuid"
)

const retention = 15 * 24 * time.Hour

var imageID = regexp.MustCompile(`^([0-9]{16,19})-([0-9a-f-]{36})$`)

// Files only manages the private ticket directory. A stored image ID carries
// its upload time, so cleanup never has to read or update the conversation.
type Files struct {
	dir    string
	cancel context.CancelFunc
	done   chan struct{}
	once   sync.Once
}

func NewFiles(dir string) *Files {
	return &Files{dir: dir}
}

func imagePath(id string) (string, time.Time, bool) {
	parts := imageID.FindStringSubmatch(id)
	if parts == nil {
		return "", time.Time{}, false
	}
	ts, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return "", time.Time{}, false
	}
	at := time.Unix(0, ts).UTC()
	return filepath.Join(at.Format(time.DateOnly), id), at, true
}

func (f *Files) Save(data [][]byte, now time.Time) ([]Image, error) {
	if len(data) == 0 {
		return nil, nil
	}
	if err := os.MkdirAll(f.dir, 0700); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(f.dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	images := make([]Image, 0, len(data))
	for _, body := range data {
		format, err := imagecontent.Inspect(body)
		if err != nil {
			f.Discard(images)
			return nil, ErrImage
		}
		id := fmt.Sprintf("%d-%s", now.UnixNano(), uuid.New().String())
		name, _, ok := imagePath(id)
		if !ok {
			f.Discard(images)
			return nil, ErrInvalid
		}
		if err = root.MkdirAll(filepath.Dir(name), 0700); err != nil {
			f.Discard(images)
			return nil, err
		}
		file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			f.Discard(images)
			return nil, err
		}
		images = append(images, Image{ID: id, MIME: format.MIME})
		_, writeErr := file.Write(body)
		if err = errors.Join(writeErr, file.Close()); err != nil {
			f.Discard(images)
			return nil, err
		}
	}
	return images, nil
}

func (f *Files) Discard(images []Image) {
	if len(images) == 0 {
		return
	}
	root, err := os.OpenRoot(f.dir)
	if err != nil {
		return
	}
	defer func() { _ = root.Close() }()
	for _, img := range images {
		if name, _, ok := imagePath(img.ID); ok {
			_ = root.Remove(name)
		}
	}
}

func (f *Files) Open(id string, now time.Time) (*os.File, error) {
	path, at, ok := imagePath(id)
	if !ok {
		return nil, ErrMissing
	}
	file, err := os.OpenInRoot(f.dir, path)
	if !errors.Is(err, fs.ErrNotExist) {
		return file, err
	}
	if !now.Before(at.Add(retention)) {
		return nil, ErrExpired
	}
	return nil, ErrMissing
}

// A persistent timestamp prevents ordinary process restarts from resetting the
// 15-day schedule. A failed deletion can be retried on the next sweep.
func (f *Files) Start() {
	ctx, cancel := context.WithCancel(context.Background())
	f.cancel = cancel
	f.done = make(chan struct{})
	go func() {
		defer close(f.done)
		for ctx.Err() == nil {
			delay, err := f.schedule(ctx, time.Now())
			if err != nil {
				slog.Warn("ticket image cleanup failed", "error", err)
				delay = retention
			}
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}()
}

func (f *Files) Stop() {
	if f.cancel != nil {
		f.once.Do(f.cancel)
		<-f.done
	}
}

func (f *Files) schedule(ctx context.Context, now time.Time) (time.Duration, error) {
	if err := os.MkdirAll(f.dir, 0700); err != nil {
		return 0, err
	}
	root, err := os.OpenRoot(f.dir)
	if err != nil {
		return 0, err
	}
	defer func() { _ = root.Close() }()
	const marker = ".last-cleanup"
	info, err := root.Stat(marker)
	if err == nil {
		if next := info.ModTime().Add(retention); next.After(now) {
			return next.Sub(now), nil
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return 0, err
	}
	if err := cleanFiles(ctx, root, now); err != nil {
		return 0, err
	}
	if err := root.WriteFile(marker, nil, 0600); err != nil {
		return 0, err
	}
	return retention, root.Chtimes(marker, now, now)
}

func cleanFiles(ctx context.Context, root *os.Root, now time.Time) error {
	days, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	cutoff := now.Add(-retention)
	var failed error
	for _, day := range days {
		if err := ctx.Err(); err != nil {
			return err
		}
		date, err := time.Parse(time.DateOnly, day.Name())
		if !day.IsDir() || err != nil || date.After(cutoff) {
			continue
		}
		files, err := fs.ReadDir(root.FS(), day.Name())
		if err != nil {
			failed = err
			continue
		}
		for _, entry := range files {
			if err := ctx.Err(); err != nil {
				return err
			}
			path, at, ok := imagePath(entry.Name())
			if !ok || !entry.Type().IsRegular() || filepath.Dir(path) != day.Name() || at.After(cutoff) {
				continue
			}
			if err := root.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				failed = err
			}
		}
		// Remove only an empty date directory. A simultaneous upload or an
		// unrelated file leaves the directory intact.
		_ = root.Remove(day.Name())
	}
	return failed
}
