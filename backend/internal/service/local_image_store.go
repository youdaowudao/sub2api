package service

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/google/uuid"
)

const localImageRetention = time.Hour

var (
	localImageTaskID         = regexp.MustCompile(`^imgtask_[0-9a-f]{32}$`)
	localImageFile           = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(png|jpg|webp|gif)$`)
	localImageTemp           = regexp.MustCompile(`^\.image-[0-9]+$`)
	errLocalImageUnavailable = errors.New("local image storage is unavailable")
)

type LocalImageReference struct {
	Key         string            `json:"key"`
	ContentType string            `json:"content_type"`
	SizeBytes   int64             `json:"size_bytes"`
	TokenHash   [sha256.Size]byte `json:"token_hash"`
}

type localImageDirectory struct {
	bytes          int64
	active         bool
	cleanupPending bool
}

// LocalImageStore owns a single private directory on one server. The cap
// covers visible files and outstanding reservations, not physical disk blocks.
type LocalImageStore struct {
	root     string
	rootInfo os.FileInfo
	baseURL  string
	maxBytes int64
	mu       sync.Mutex
	used     int64
	dirs     map[string]*localImageDirectory
	stop     chan struct{}
	done     chan struct{}
	stopOnce sync.Once
}

func NewLocalImageStore(dir, baseURL string, maxBytes int64) (*LocalImageStore, error) {
	origin, err := url.Parse(baseURL)
	if err != nil || origin.Scheme != "https" || origin.Hostname() == "" || origin.User != nil ||
		(origin.Path != "" && origin.Path != "/") || origin.RawPath != "" || origin.RawQuery != "" || origin.ForceQuery || origin.Fragment != "" || strings.Contains(baseURL, "#") {
		return nil, errors.New("local image base URL must be an HTTPS origin")
	}
	if !filepath.IsAbs(dir) || filepath.Clean(dir) == string(filepath.Separator) || maxBytes <= 0 {
		return nil, errors.New("local image directory must be absolute and capacity must be positive")
	}
	dir = filepath.Clean(dir)
	// Refuse links along the existing directory chain before creating anything.
	for parent := dir; ; parent = filepath.Dir(parent) {
		info, statErr := os.Lstat(parent)
		if statErr == nil && !info.IsDir() {
			return nil, errors.New("local image directory chain is not a directory")
		}
		if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
			return nil, errors.New("cannot inspect local image directory")
		}
		if parent == filepath.Dir(parent) {
			break
		}
	}
	_, existingErr := os.Lstat(dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, errors.New("cannot create local image directory")
	}
	if errors.Is(existingErr, os.ErrNotExist) {
		if err := os.Chmod(dir, 0o700); err != nil {
			return nil, errors.New("cannot set private local image directory permissions")
		}
	}
	info, err := privateImageDirectory(dir)
	if err != nil {
		return nil, err
	}
	s := &LocalImageStore{root: dir, rootInfo: info, baseURL: strings.TrimSuffix(baseURL, "/"), maxBytes: maxBytes,
		dirs: make(map[string]*localImageDirectory), stop: make(chan struct{}), done: make(chan struct{})}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, errors.New("cannot scan local image directory")
	}
	for _, entry := range entries {
		id := entry.Name()
		if !localImageTaskID.MatchString(id) {
			return nil, errors.New("unexpected entry in local image directory")
		}
		files, err := s.taskFiles(id)
		if err != nil {
			return nil, err
		}
		d := &localImageDirectory{}
		for _, file := range files {
			if file.Size() > math.MaxInt64-s.used {
				return nil, errors.New("local image directory size overflow")
			}
			d.bytes += file.Size()
			s.used += file.Size()
		}
		s.dirs[id] = d
	}
	// Verify the configured directory really permits creation. A crash
	// between mkdir and removal leaves an ordinary empty task directory
	// that the next startup can recognize and clean.
	probe := filepath.Join(dir, "imgtask_"+strings.ReplaceAll(uuid.NewString(), "-", ""))
	if err := os.Mkdir(probe, 0o700); err != nil {
		return nil, errors.New("local image directory is not writable")
	}
	if err := os.Remove(probe); err != nil {
		return nil, errors.New("local image directory write check failed")
	}
	s.cleanup(time.Now())
	go s.cleanLoop()
	return s, nil
}

func privateImageDirectory(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		return nil, errors.New("local image directory must be private (0700)")
	}
	return info, nil
}

func (s *LocalImageStore) checkRoot() error {
	info, err := privateImageDirectory(s.root)
	if err != nil || !os.SameFile(s.rootInfo, info) {
		return errLocalImageUnavailable
	}
	return nil
}

func (s *LocalImageStore) taskFiles(id string) ([]os.FileInfo, error) {
	if !localImageTaskID.MatchString(id) {
		return nil, errLocalImageUnavailable
	}
	dir := filepath.Join(s.root, id)
	if _, err := privateImageDirectory(dir); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, errLocalImageUnavailable
	}
	files := make([]os.FileInfo, 0, len(entries))
	for _, entry := range entries {
		if !localImageFile.MatchString(entry.Name()) && !localImageTemp.MatchString(entry.Name()) {
			return nil, errLocalImageUnavailable
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
			return nil, errLocalImageUnavailable
		}
		files = append(files, info)
	}
	return files, nil
}

func (s *LocalImageStore) available() bool {
	if s == nil || s.checkRoot() != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.used < s.maxBytes
}

func (s *LocalImageStore) cleanLoop() {
	defer close(s.done)
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-ticker.C:
			s.cleanup(time.Now())
		}
	}
}

func (s *LocalImageStore) Stop() {
	s.stopOnce.Do(func() { close(s.stop) })
	<-s.done
}

func (s *LocalImageStore) cleanup(now time.Time) {
	if s.checkRoot() != nil {
		logger.L().Warn("image_storage.local_directory_unavailable")
		return
	}
	// The map includes every task directory discovered at startup or created
	// by this process. Copy IDs so the lock is only held per directory.
	s.mu.Lock()
	ids := make([]string, 0, len(s.dirs))
	for id := range s.dirs {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	for _, id := range ids {
		s.cleanupTask(id, now)
	}
}

func (s *LocalImageStore) cleanupTask(id string, now time.Time) {
	s.mu.Lock()
	d := s.dirs[id]
	if d == nil || d.active {
		s.mu.Unlock()
		return
	}
	// Use the same exclusion as a writer, but don't hold the quota lock
	// during filesystem reads or deletion.
	d.active = true
	s.mu.Unlock()
	removed, pending := s.removeExpiredTask(id, d.cleanupPending, now)
	s.mu.Lock()
	defer s.mu.Unlock()
	if removed {
		s.used -= d.bytes
		delete(s.dirs, id)
	} else {
		d.active = false
		d.cleanupPending = pending
	}
}

func (s *LocalImageStore) removeExpiredTask(id string, pending bool, now time.Time) (removed, retry bool) {
	if s.checkRoot() != nil {
		return false, pending
	}
	dir := filepath.Join(s.root, id)
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return true, false
	}
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		logger.L().Warn("image_storage.local_cleanup_directory_unavailable")
		return false, pending
	}
	if !pending && now.Before(info.ModTime().Add(localImageRetention)) {
		return false, false
	}
	files, err := s.taskFiles(id)
	if err == nil {
		for _, f := range files {
			if err = os.Remove(filepath.Join(dir, f.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
				break
			}
			err = nil
		}
	}
	if err == nil {
		err = os.Remove(dir)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		// Keep the original expiry when possible, including across restarts.
		_ = os.Chtimes(dir, info.ModTime(), info.ModTime())
		logger.L().Warn("image_storage.local_cleanup_failed")
		return false, true
	}
	return true, false
}

type localImageWriter struct {
	store   *LocalImageStore
	id      string
	refs    []LocalImageReference
	started bool
}

func (w *localImageWriter) start() error {
	s, id := w.store, w.id
	if !localImageTaskID.MatchString(id) || s.checkRoot() != nil {
		return fmt.Errorf("%w: image directory is unavailable", errLocalImageUnavailable)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.dirs[id]; exists {
		return fmt.Errorf("%w: task directory already exists", errLocalImageUnavailable)
	}
	if s.used >= s.maxBytes {
		return fmt.Errorf("%w: local capacity limit reached", errLocalImageUnavailable)
	}
	dir := filepath.Join(s.root, id)
	if err := os.Mkdir(dir, 0o700); err != nil {
		return fmt.Errorf("%w: could not create task directory", errLocalImageUnavailable)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		_ = os.Remove(dir)
		return errLocalImageUnavailable
	}
	s.dirs[id] = &localImageDirectory{active: true}
	w.started = true
	return nil
}

func (w *localImageWriter) end() {
	if !w.started {
		return
	}
	w.store.mu.Lock()
	defer w.store.mu.Unlock()
	w.store.dirs[w.id].active = false
}

func (w *localImageWriter) complete(at time.Time) error {
	if err := os.Chtimes(filepath.Join(w.store.root, w.id), at, at); err != nil {
		return errLocalImageUnavailable
	}
	return nil
}

func validLocalImage(data []byte, contentType string) bool {
	if len(data) == 0 || detectedImageContentType(data) != contentType {
		return false
	}
	switch contentType {
	case "image/png":
		return len(data) >= 45 && bytes.HasSuffix(data, []byte{0, 0, 0, 0, 'I', 'E', 'N', 'D', 0xae, 0x42, 0x60, 0x82})
	case "image/jpeg":
		return len(data) >= 4 && bytes.HasSuffix(data, []byte{0xff, 0xd9})
	case "image/gif":
		return len(data) >= 14 && data[len(data)-1] == 0x3b
	case "image/webp":
		return len(data) >= 20 && uint64(binary.LittleEndian.Uint32(data[4:8]))+8 == uint64(len(data))
	default:
		return false
	}
}

func (w *localImageWriter) Save(ctx context.Context, _ string, contentType string, data []byte) (string, error) {
	if !validLocalImage(data, contentType) {
		return "", errors.New("generated image is empty, unsupported or incomplete")
	}
	if ctx.Err() != nil {
		return "", errLocalImageUnavailable
	}
	if !w.started {
		if err := w.start(); err != nil {
			return "", err
		}
	}
	s := w.store
	if s.checkRoot() != nil {
		return "", errLocalImageUnavailable
	}
	dir := filepath.Join(s.root, w.id)
	if _, err := privateImageDirectory(dir); err != nil {
		return "", errLocalImageUnavailable
	}
	index := len(w.refs)
	name := strconv.Itoa(index) + extensionForContentType(contentType)
	if _, err := os.Lstat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
		return "", errLocalImageUnavailable
	}
	var token [32]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", errLocalImageUnavailable
	}
	size := int64(len(data))
	s.mu.Lock()
	if size > s.maxBytes-s.used {
		s.mu.Unlock()
		return "", fmt.Errorf("%w: local capacity limit reached", errLocalImageUnavailable)
	}
	s.used += size
	s.dirs[w.id].bytes += size
	s.mu.Unlock()

	var temp string
	saved := false
	defer func() {
		if saved {
			return
		}
		var removeErr error
		if temp != "" {
			removeErr = os.Remove(temp)
		}
		if removeErr == nil || errors.Is(removeErr, os.ErrNotExist) {
			s.mu.Lock()
			s.used -= size
			s.dirs[w.id].bytes -= size
			s.mu.Unlock()
		}
	}()
	file, err := os.CreateTemp(dir, ".image-")
	if err != nil {
		return "", fmt.Errorf("%w: could not open temporary image file", errLocalImageUnavailable)
	}
	temp = file.Name()
	if err := file.Chmod(0o600); err != nil {
		_ = file.Close()
		return "", fmt.Errorf("%w: could not set private file permissions", errLocalImageUnavailable)
	}
	n, writeErr := file.Write(data)
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil || n != len(data) || ctx.Err() != nil {
		return "", fmt.Errorf("%w: could not finish writing image file", errLocalImageUnavailable)
	}
	if err := os.Rename(temp, filepath.Join(dir, name)); err != nil {
		return "", fmt.Errorf("%w: could not finalize image file", errLocalImageUnavailable)
	}
	saved = true
	w.refs = append(w.refs, LocalImageReference{
		Key: w.id + "/" + name, ContentType: contentType, SizeBytes: size, TokenHash: sha256.Sum256(token[:]),
	})
	return fmt.Sprintf("%s/v1/images/tasks/%s/content/%d?token=%s", s.baseURL, w.id, index, base64.RawURLEncoding.EncodeToString(token[:])), nil
}

type LocalImageDownload struct {
	Reader      io.ReadCloser
	ContentType string
	SizeBytes   int64
	ExpiresAt   int64
}

func (d *LocalImageDownload) Expired() bool { return time.Now().Unix() >= d.ExpiresAt }

func (s *LocalImageStore) openResult(id string, index int, ref LocalImageReference, expiresAt int64) (*LocalImageDownload, error) {
	if s == nil || s.checkRoot() != nil || !localImageTaskID.MatchString(id) ||
		ref.SizeBytes <= 0 || ref.Key != id+"/"+strconv.Itoa(index)+extensionForContentType(ref.ContentType) {
		return nil, errLocalImageUnavailable
	}
	switch ref.ContentType {
	case "image/png", "image/jpeg", "image/webp", "image/gif":
	default:
		return nil, errLocalImageUnavailable
	}
	if _, err := privateImageDirectory(filepath.Join(s.root, id)); err != nil {
		return nil, errLocalImageUnavailable
	}
	path := filepath.Join(s.root, ref.Key)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || info.Size() != ref.SizeBytes {
		return nil, errLocalImageUnavailable
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, errLocalImageUnavailable
	}
	current, err := file.Stat()
	if err != nil || !os.SameFile(info, current) || current.Size() != ref.SizeBytes {
		_ = file.Close()
		return nil, errLocalImageUnavailable
	}
	reader := bufio.NewReader(file)
	if _, err := reader.Peek(1); err != nil {
		_ = file.Close()
		return nil, errLocalImageUnavailable
	}
	return &LocalImageDownload{Reader: struct {
		io.Reader
		io.Closer
	}{reader, file}, ContentType: ref.ContentType, SizeBytes: ref.SizeBytes, ExpiresAt: expiresAt}, nil
}
