package service

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/imagecontent"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/google/uuid"
	"golang.org/x/net/idna"
)

const (
	localImageRetention             = time.Hour
	localImageCleanupInterval       = time.Minute
	defaultLocalImageCapacity int64 = 10 << 30
)

var (
	localImageTaskID         = regexp.MustCompile(`^imgtask_[0-9a-f]{32}$`)
	localImageFile           = regexp.MustCompile(`^(0|[1-9][0-9]*)\.[a-z0-9]+$`)
	localImageTemp           = regexp.MustCompile(`^\.image-[0-9]+$`)
	errLocalImageUnavailable = errors.New("local image storage is unavailable")
	localImageDomainProfile  = idna.New(idna.MapForLookup(), idna.CheckHyphens(false))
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
type localImageQuota struct {
	sync.Mutex
	used int64
}

type LocalImageStore struct {
	root        string
	rootInfo    os.FileInfo
	baseURL     string
	maxBytes    int64
	quota       *localImageQuota
	used        int64
	dirs        map[string]*localImageDirectory
	stop        chan struct{}
	done        chan struct{}
	stopOnce    sync.Once
	sharedOwner *ImageStorageSettingService
}

func normalizeLocalImageOrigin(baseURL string) (string, error) {
	baseURL = strings.TrimSpace(baseURL)
	origin, err := url.Parse(baseURL)
	invalid := errors.New("enter a valid HTTPS API download address without a path, credentials, query, or fragment")
	if err != nil || origin.Scheme != "https" || origin.User != nil ||
		(origin.Path != "" && origin.Path != "/") || origin.RawPath != "" || origin.RawQuery != "" || origin.ForceQuery || origin.Fragment != "" || strings.Contains(baseURL, "#") {
		return "", invalid
	}
	host, port := origin.Hostname(), origin.Port()
	if strings.ContainsAny(origin.Host, "[]") || strings.Contains(host, ":") {
		if !strings.Contains(host, ":") || net.ParseIP(host) == nil || !strings.HasPrefix(origin.Host, "["+host+"]") {
			return "", invalid
		}
	} else {
		ascii, err := localImageDomainProfile.ToASCII(host)
		if err != nil || !validLocalImageOriginHost(ascii) {
			return "", invalid
		}
		if port == "" && !strings.HasSuffix(origin.Host, ":") {
			origin.Host = ascii
		} else {
			origin.Host = net.JoinHostPort(ascii, port)
		}
	}
	if port != "" || strings.HasSuffix(origin.Host, ":") {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return "", errors.New("enter a valid port for the HTTPS API download address")
		}
	}
	return strings.TrimSuffix(origin.String(), "/"), nil
}

func validLocalImageOriginHost(host string) bool {
	host = strings.TrimSuffix(host, ".")
	if net.ParseIP(host) != nil {
		return true
	}
	if len(host) == 0 || len(host) > 253 {
		return false
	}
	labels := strings.Split(host, ".")
	last := strings.ToLower(labels[len(labels)-1])
	// Browsers interpret a hostname ending in a number as an IPv4
	// address. Require a valid IP above instead of saving a broken link.
	if strings.Trim(last, "0123456789") == "" ||
		strings.HasPrefix(last, "0x") && strings.Trim(last[2:], "0123456789abcdef") == "" {
		return false
	}
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
		for _, char := range label {
			if (char < 'a' || char > 'z') && (char < 'A' || char > 'Z') && (char < '0' || char > '9') && char != '-' {
				return false
			}
		}
	}
	return true
}

func normalizeLocalImageDir(dir string) (string, error) {
	dir = filepath.Clean(strings.TrimSpace(dir))
	if !filepath.IsAbs(dir) || dir == string(filepath.Separator) {
		return "", errors.New("enter an absolute path to a private image directory")
	}
	return dir, nil
}

func NewLocalImageStore(dir, baseURL string, maxBytes int64) (*LocalImageStore, error) {
	origin, err := normalizeLocalImageOrigin(baseURL)
	if err != nil {
		return nil, err
	}
	store, err := openLocalImageStore(dir, maxBytes, true)
	if err != nil {
		return nil, err
	}
	if err := store.probeWritable(); err != nil {
		return nil, err
	}
	store.baseURL = origin
	store.stop, store.done = make(chan struct{}), make(chan struct{})
	store.cleanup(time.Now())
	go store.cleanLoop()
	return store, nil
}

// openLocalImageStore inventories a directory before publication. It never
// cleans files or starts a worker, so an unsuccessful save cannot alter results.
func openLocalImageStore(dir string, maxBytes int64, create bool) (*LocalImageStore, error) {
	dir, err := normalizeLocalImageDir(dir)
	if err != nil {
		return nil, err
	}
	if maxBytes <= 0 {
		return nil, errors.New("local image capacity must be positive")
	}
	if err := checkLocalImageDirectoryChain(dir); err != nil {
		return nil, err
	}
	_, existingErr := os.Lstat(dir)
	if errors.Is(existingErr, os.ErrNotExist) && create {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, errors.New("cannot create the image directory")
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			return nil, errors.New("cannot set private image directory permissions")
		}
	} else if existingErr != nil {
		if errors.Is(existingErr, os.ErrNotExist) {
			return nil, os.ErrNotExist
		}
		return nil, errors.New("cannot inspect the image directory")
	}
	info, err := privateImageDirectory(dir)
	if err != nil {
		return nil, err
	}
	s := &LocalImageStore{root: dir, rootInfo: info, maxBytes: maxBytes, quota: &localImageQuota{},
		dirs: make(map[string]*localImageDirectory)}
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
			return nil, errors.New("an existing image task directory contains files with invalid names or permissions")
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
	s.quota.used = s.used
	return s, nil
}

func checkLocalImageDirectoryChain(dir string) error {
	// Refuse links along the existing directory chain before creating anything.
	for parent := dir; ; parent = filepath.Dir(parent) {
		info, statErr := os.Lstat(parent)
		if statErr == nil && !info.IsDir() {
			return errors.New("local image directory chain is not a directory")
		}
		if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
			return errors.New("cannot inspect local image directory")
		}
		if parent == filepath.Dir(parent) {
			break
		}
	}
	return nil
}

func (s *LocalImageStore) probeWritable() error {
	if err := checkLocalImageDirectoryChain(s.root); err != nil {
		return err
	}
	if err := s.checkRoot(); err != nil {
		return errors.New("the image directory permissions or location have changed")
	}
	probe := filepath.Join(s.root, "imgtask_"+strings.ReplaceAll(uuid.NewString(), "-", ""))
	if err := os.Mkdir(probe, 0o700); err != nil {
		return errors.New("the image directory is not writable")
	}
	file, err := os.CreateTemp(probe, ".image-")
	if err != nil {
		_ = os.Remove(probe)
		return errors.New("cannot create a file in the image directory")
	}
	path := file.Name()
	content := []byte{1}
	written, writeErr := file.Write(content)
	closeErr := file.Close()
	read, readErr := os.ReadFile(path)
	removeErr := os.Remove(path)
	dirErr := os.Remove(probe)
	if written != len(content) || writeErr != nil || closeErr != nil ||
		readErr != nil || !bytes.Equal(read, content) || removeErr != nil || dirErr != nil {
		return errors.New("cannot write, read, and remove a file in the image directory")
	}
	return nil
}

func (s *LocalImageStore) empty() bool {
	s.quota.Lock()
	defer s.quota.Unlock()
	return s.used == 0 && len(s.dirs) == 0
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
		if !localImageTemp.MatchString(entry.Name()) && (!localImageFile.MatchString(entry.Name()) || !imagecontent.IsExtension(filepath.Ext(entry.Name()))) {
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
	if s.sharedOwner != nil {
		return true // shared admission has already checked the full authoritative inventory
	}
	s.quota.Lock()
	defer s.quota.Unlock()
	return s.quota.used < s.maxBytes
}

func (s *LocalImageStore) cleanLoop() {
	defer close(s.done)
	ticker := time.NewTicker(localImageCleanupInterval)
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
	if s.stop == nil {
		return
	}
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
	s.quota.Lock()
	ids := make([]string, 0, len(s.dirs))
	for id := range s.dirs {
		ids = append(ids, id)
	}
	s.quota.Unlock()
	for _, id := range ids {
		s.cleanupTask(id, now)
	}
}

func (s *LocalImageStore) cleanupTask(id string, now time.Time) {
	s.quota.Lock()
	d := s.dirs[id]
	if d == nil || d.active {
		s.quota.Unlock()
		return
	}
	// Use the same exclusion as a writer, but don't hold the quota lock
	// during filesystem reads or deletion.
	d.active = true
	s.quota.Unlock()
	removed, pending := s.removeExpiredTask(id, d.cleanupPending, now)
	s.quota.Lock()
	defer s.quota.Unlock()
	if removed {
		s.used -= d.bytes
		s.quota.used -= d.bytes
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
	baseURL  string
	store    *LocalImageStore
	id       string
	refs     []LocalImageReference
	started  bool
	taskLock *os.File
}

func (w *localImageWriter) start() error {
	s, id := w.store, w.id
	if !localImageTaskID.MatchString(id) || s.checkRoot() != nil {
		return fmt.Errorf("%w: image directory is unavailable", errLocalImageUnavailable)
	}
	if s.sharedOwner != nil {
		// The shared quota lock is held by saveValidated while creating the
		// task directory. The task lock protects it between image writes.
		dir := filepath.Join(s.root, id)
		if err := os.Mkdir(dir, 0o700); err != nil {
			return errLocalImageUnavailable
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			_ = os.Remove(dir)
			return errLocalImageUnavailable
		}
		info, err := privateImageDirectory(dir)
		if err == nil {
			w.taskLock, err = lockLocalImageDirectory(context.Background(), dir, info, true, false)
		}
		if err != nil || w.taskLock == nil {
			_ = os.Remove(dir)
			return errLocalImageUnavailable
		}
		w.started = true
		return nil
	}
	s.quota.Lock()
	defer s.quota.Unlock()
	if _, exists := s.dirs[id]; exists {
		return fmt.Errorf("%w: task directory already exists", errLocalImageUnavailable)
	}
	if s.quota.used >= s.maxBytes {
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
	if w.store.sharedOwner != nil {
		if w.taskLock != nil {
			_ = w.taskLock.Close()
			w.taskLock = nil
		}
		return
	}
	w.store.quota.Lock()
	defer w.store.quota.Unlock()
	w.store.dirs[w.id].active = false
}

func (w *localImageWriter) complete(at time.Time) error {
	if err := os.Chtimes(filepath.Join(w.store.root, w.id), at, at); err != nil {
		return errLocalImageUnavailable
	}
	return nil
}

func (w *localImageWriter) Save(ctx context.Context, _ string, _ string, data []byte) (string, error) {
	_, contentType, err := inspectImageOriginal(ctx, data, defaultImageMaxDownloadBytes)
	if err != nil {
		return "", err
	}
	return w.saveValidated(ctx, contentType, data)
}

func (w *localImageWriter) saveValidated(ctx context.Context, contentType string, data []byte) (string, error) {
	if ctx.Err() != nil {
		return "", errLocalImageUnavailable
	}
	s := w.store
	size := int64(len(data))
	if s.sharedOwner != nil {
		release, err := w.reserveSharedWrite(ctx, size)
		if err != nil {
			return "", err
		}
		defer release()
	}
	if !w.started {
		if err := w.start(); err != nil {
			return "", err
		}
	}
	if s.checkRoot() != nil {
		return "", errLocalImageUnavailable
	}
	dir := filepath.Join(s.root, w.id)
	if _, err := privateImageDirectory(dir); err != nil {
		return "", errLocalImageUnavailable
	}
	index := len(w.refs)
	name := filepath.Base(strconv.Itoa(index) + extensionForContentType(contentType))
	if _, err := os.Lstat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
		return "", errLocalImageUnavailable
	}
	var token [32]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", errLocalImageUnavailable
	}
	if s.sharedOwner == nil {
		s.quota.Lock()
		if size > s.maxBytes-s.quota.used {
			s.quota.Unlock()
			return "", fmt.Errorf("%w: local capacity limit reached", errLocalImageUnavailable)
		}
		s.used += size
		s.quota.used += size
		s.dirs[w.id].bytes += size
		s.quota.Unlock()
	}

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
		if s.sharedOwner == nil && (removeErr == nil || errors.Is(removeErr, os.ErrNotExist)) {
			s.quota.Lock()
			s.used -= size
			s.quota.used -= size
			s.dirs[w.id].bytes -= size
			s.quota.Unlock()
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
	baseURL := w.baseURL
	if baseURL == "" {
		baseURL = s.baseURL
	}
	return fmt.Sprintf("%s/v1/images/tasks/%s/content/%d?token=%s", baseURL, w.id, index, base64.RawURLEncoding.EncodeToString(token[:])), nil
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
	if _, ok := imagecontent.ForMIME(ref.ContentType); !ok {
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
