//go:build !red_old

package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func localTestPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 8, 8))))
	return buf.Bytes()
}

func testLocalStore(t *testing.T, cap int64) *LocalImageStore {
	t.Helper()
	s, err := NewLocalImageStore(filepath.Join(t.TempDir(), "results"), "https://api.example.test/", cap)
	require.NoError(t, err)
	t.Cleanup(s.Stop)
	return s
}

type countedLocalTaskStore struct {
	record            *ImageTaskRecord
	gets, sets        int
	claims            int
	claimErr          error
	failSets          int
	persistOnError    bool
	terminalCASReplay bool
	beforeTerminalCAS func()
	confirmReadErr    error
	cancelOnFailure   context.CancelFunc
	getErr            error
	attempts          [][]byte
}

func (s *countedLocalTaskStore) Save(_ context.Context, record *ImageTaskRecord, _ time.Duration) error {
	s.sets++
	raw, err := json.Marshal(record)
	if err != nil {
		return err
	}
	s.attempts = append(s.attempts, raw)
	failed := s.failSets > 0
	if failed {
		s.failSets--
	}
	if !failed || s.persistOnError {
		var saved ImageTaskRecord
		if err := json.Unmarshal(raw, &saved); err != nil {
			return err
		}
		s.record = &saved
	}
	if failed {
		if s.cancelOnFailure != nil {
			s.cancelOnFailure()
		}
		return errors.New("synthetic record write failure")
	}
	return nil
}

func (s *countedLocalTaskStore) CompareAndSwap(ctx context.Context, before, after *ImageTaskRecord, ttl time.Duration) (bool, error) {
	if ttl > 0 && s.beforeTerminalCAS != nil {
		s.beforeTerminalCAS()
		s.beforeTerminalCAS = nil
	}
	if s.record == nil {
		return false, ErrImageTaskNotFound
	}
	current, err := json.Marshal(s.record)
	if err != nil {
		return false, err
	}
	expected, err := json.Marshal(before)
	if err != nil {
		return false, err
	}
	if ttl == 0 {
		s.claims++
		if s.claimErr != nil {
			return false, s.claimErr
		}
		if !bytes.Equal(current, expected) {
			return false, nil
		}
		copy := *after
		s.record = &copy
		return true, nil
	}
	if !bytes.Equal(current, expected) {
		s.sets++
		raw, err := json.Marshal(after)
		if err != nil {
			return false, err
		}
		s.attempts = append(s.attempts, raw)
		return false, nil
	}
	err = s.Save(ctx, after, ttl)
	if s.terminalCASReplay && err == nil {
		s.getErr = s.confirmReadErr
		return false, nil // Redis committed, but a replay sees the terminal value.
	}
	return err == nil, err
}

func (s *countedLocalTaskStore) Get(_ context.Context, id string) (*ImageTaskRecord, error) {
	s.gets++
	if s.getErr != nil {
		return nil, s.getErr
	}
	if s.record == nil || s.record.ID != id {
		return nil, ErrImageTaskNotFound
	}
	copy := *s.record
	return &copy, nil
}

func localTestTaskService(store *countedLocalTaskStore, local *LocalImageStore, client *http.Client) *ImageTaskService {
	u := NewImageResultUploader(nil, "", 0, client)
	u.localStore = local
	s := NewImageTaskServiceWithUploader(store, u, 24*time.Hour, defaultImageTaskExecutionTimeout)
	s.localStore = local
	return s
}

func localTestResult(t *testing.T, data []byte) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"data": []map[string]string{{"b64_json": base64.StdEncoding.EncodeToString(data), "revised_prompt": "kept"}}})
	require.NoError(t, err)
	return raw
}

func localTestToken(t *testing.T, link string) string {
	t.Helper()
	u, err := url.Parse(link)
	require.NoError(t, err)
	require.Equal(t, "https", u.Scheme)
	require.Equal(t, "api.example.test", u.Host)
	return u.Query().Get("token")
}

func TestLocalImageTaskLifecycleAndReads(t *testing.T) {
	data := localTestPNG(t)
	local := testLocalStore(t, 1<<20)
	store := &countedLocalTaskStore{}
	var upstreamReads int
	client := &http.Client{Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		upstreamReads++
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"image/png"}}, Body: io.NopCloser(bytes.NewReader(data))}, nil
	})}
	svc := localTestTaskService(store, local, client)
	ctx := context.Background()
	owner := ImageTaskOwner{UserID: 7, APIKeyID: 9}
	binding, err := svc.ResolveForSubmit()
	require.NoError(t, err)
	task, err := svc.CreateBound(ctx, owner, binding)
	require.NoError(t, err)
	require.Equal(t, 1, store.sets)
	require.Zero(t, store.gets)
	require.Equal(t, "local", store.record.StorageKind)
	raw, err := json.Marshal(map[string]any{"data": []map[string]string{
		{"b64_json": base64.StdEncoding.EncodeToString(data), "revised_prompt": "kept"},
		{"url": "https://upstream.example.test/original.png"},
	}})
	require.NoError(t, err)
	require.NoError(t, svc.CompleteBound(ctx, task.ID, http.StatusOK, raw, binding))
	require.Equal(t, 2, store.sets)
	require.Equal(t, 1, store.claims)
	require.Equal(t, 1, store.gets)
	require.Equal(t, 1, upstreamReads)
	require.Equal(t, "completed", store.record.Status)
	require.Len(t, store.record.LocalResults, 2)
	require.Equal(t, int64(len(data)*2), local.used)
	require.Equal(t, *store.record.CompletedAt+3600, store.record.ResultExpiresAt)
	dir := filepath.Join(local.root, task.ID)
	stat, err := os.Stat(dir)
	require.NoError(t, err)
	require.Equal(t, *store.record.CompletedAt, stat.ModTime().Unix())
	require.Equal(t, os.FileMode(0o700), stat.Mode().Perm())
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, files, 2)
	for _, file := range files {
		info, err := file.Info()
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
		require.Equal(t, int64(len(data)), info.Size())
	}
	_, err = svc.Get(ctx, ImageTaskOwner{UserID: 7, APIKeyID: 10}, task.ID)
	require.ErrorIs(t, err, ErrImageTaskNotFound)
	view, err := svc.Get(ctx, owner, task.ID)
	require.NoError(t, err)
	require.NotContains(t, string(view.Result), "b64_json")
	require.Contains(t, string(view.Result), "kept")
	public, err := json.Marshal(view)
	require.NoError(t, err)
	require.NotContains(t, string(public), "token_hash")
	require.NotContains(t, string(public), "local_results")
	require.Equal(t, store.record.ResultExpiresAt, view.ResultExpiresAt)
	var parsed struct {
		Data []struct {
			URL string `json:"url"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(view.Result, &parsed))
	token0 := localTestToken(t, parsed.Data[0].URL)
	token1 := localTestToken(t, parsed.Data[1].URL)
	require.NotEqual(t, token0, token1)
	require.Equal(t, parsed.Data[0].URL, view.ImageURL)
	before := store.gets
	_, err = svc.OpenLocalResult(ctx, task.ID, "0", "invalid")
	require.ErrorIs(t, err, ErrImageTaskNotFound)
	require.Equal(t, before, store.gets)
	_, err = svc.OpenLocalResult(ctx, task.ID, "0", token1)
	require.ErrorIs(t, err, ErrImageTaskNotFound)
	require.Equal(t, before+1, store.gets)
	for i := 0; i < 2; i++ {
		d, err := svc.OpenLocalResult(ctx, task.ID, "0", token0)
		require.NoError(t, err)
		got, err := io.ReadAll(d.Reader)
		require.NoError(t, err)
		require.NoError(t, d.Reader.Close())
		require.Equal(t, data, got)
		require.Equal(t, "image/png", d.ContentType)
	}
	require.Equal(t, before+3, store.gets)
	_, err = svc.OpenLocalResult(ctx, task.ID, "2", token0)
	require.ErrorIs(t, err, ErrImageTaskNotFound)
	store.getErr = errors.New("synthetic record read failure")
	_, err = svc.OpenLocalResult(ctx, task.ID, "0", token0)
	require.ErrorIs(t, err, ErrImageResultUnavailable)
	store.getErr = nil
	ref := &store.record.LocalResults[0]
	ref.SizeBytes++
	_, err = svc.OpenLocalResult(ctx, task.ID, "0", token0)
	require.ErrorIs(t, err, ErrImageResultUnavailable)
	ref.SizeBytes--
	require.Equal(t, 2, store.sets)
	require.Equal(t, 1, upstreamReads)
	// Disabled submissions do not invalidate completed images or extend TTL.
	svc.enabled = false
	_, err = svc.ResolveForSubmit()
	require.ErrorIs(t, err, ErrImageTasksDisabled)
	d, err := svc.OpenLocalResult(ctx, task.ID, "1", token1)
	require.NoError(t, err)
	require.NoError(t, d.Reader.Close())
	// Restart with the same directory recovers the exact bytes and quota.
	local.Stop()
	restarted, err := NewLocalImageStore(local.root, local.baseURL, local.maxBytes)
	require.NoError(t, err)
	t.Cleanup(restarted.Stop)
	require.Equal(t, local.used, restarted.used)
	svc.localStore = restarted
	d, err = svc.OpenLocalResult(ctx, task.ID, "1", token1)
	require.NoError(t, err)
	require.NoError(t, d.Reader.Close())
	epoch := time.Unix(store.record.ResultExpiresAt, 0)
	restarted.cleanup(epoch.Add(-time.Second))
	require.DirExists(t, dir)
	store.record.ResultExpiresAt = time.Now().Unix()
	_, err = svc.OpenLocalResult(ctx, task.ID, "0", token0)
	require.ErrorIs(t, err, ErrImageResultExpired)
	restarted.cleanup(epoch)
	require.NoDirExists(t, dir)
	require.Zero(t, restarted.used)
	view, err = svc.Get(ctx, owner, task.ID)
	require.NoError(t, err)
	require.Equal(t, "completed", view.Status)
	require.Equal(t, parsed.Data[0].URL, view.ImageURL)
	require.Equal(t, 2, store.sets)
}

func TestLocalImageQuotaConcurrentAndActiveCleanup(t *testing.T) {
	data := localTestPNG(t)
	s := testLocalStore(t, int64(len(data)))
	a := &localImageWriter{store: s, id: "imgtask_" + strings.Repeat("a", 32)}
	b := &localImageWriter{store: s, id: "imgtask_" + strings.Repeat("b", 32)}
	require.NoError(t, a.start())
	require.NoError(t, b.start())
	var saved atomic.Int32
	var wg sync.WaitGroup
	for _, w := range []*localImageWriter{a, b} {
		wg.Add(1)
		go func(w *localImageWriter) {
			defer wg.Done()
			if _, err := w.Save(context.Background(), "", "image/png", data); err == nil {
				saved.Add(1)
			}
		}(w)
	}
	wg.Wait()
	require.Equal(t, int32(1), saved.Load())
	require.Equal(t, int64(len(data)), s.used)
	require.False(t, s.available())
	s.cleanup(time.Now().Add(2 * time.Hour))
	require.DirExists(t, filepath.Join(s.root, a.id))
	require.DirExists(t, filepath.Join(s.root, b.id))
	a.end()
	b.end()
	s.cleanup(time.Now().Add(2 * time.Hour))
	require.Zero(t, s.used)
	require.True(t, s.available())
}

func TestLocalImageFailureDoesNotPublishPartialResult(t *testing.T) {
	data := localTestPNG(t)
	for _, tc := range []struct {
		name   string
		cap    int64
		second map[string]string
		want   string
	}{
		{"capacity", int64(len(data)), map[string]string{"b64_json": base64.StdEncoding.EncodeToString(data)}, "image_result_unavailable"},
		{"not_image", 1 << 20, map[string]string{"b64_json": base64.StdEncoding.EncodeToString([]byte("not an image"))}, "result_unknown"},
		{"truncated", 1 << 20, map[string]string{"b64_json": base64.StdEncoding.EncodeToString(data[:len(data)-4])}, "result_unknown"},
		{"missing", 1 << 20, map[string]string{}, "result_unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local := testLocalStore(t, tc.cap)
			store := &countedLocalTaskStore{}
			svc := localTestTaskService(store, local, nil)
			binding, err := svc.ResolveForSubmit()
			require.NoError(t, err)
			task, err := svc.CreateBound(context.Background(), ImageTaskOwner{UserID: 7, APIKeyID: 9}, binding)
			require.NoError(t, err)
			raw, err := json.Marshal(map[string]any{"data": []map[string]string{{"b64_json": base64.StdEncoding.EncodeToString(data)}, tc.second}})
			require.NoError(t, err)
			require.NoError(t, svc.CompleteBound(context.Background(), task.ID, 200, raw, binding))
			require.Equal(t, ImageTaskStatusFailed, store.record.Status)
			require.Contains(t, string(store.record.Error), tc.want)
			require.Empty(t, store.record.Result)
			require.Empty(t, store.record.LocalResults)
			require.Zero(t, store.record.ResultExpiresAt)
			require.Equal(t, int64(len(data)), local.used)
			local.cleanup(time.Now().Add(2 * time.Hour))
			require.Zero(t, local.used)
		})
	}
}

func TestLocalImageTaskCompletionRetryAndUnknown(t *testing.T) {
	for _, tc := range []struct {
		name       string
		fail       int
		persist    bool
		wantStatus string
	}{
		{"retry_once", 1, false, "completed"},
		{"uncertain_committed", 2, true, "completed"},
		{"uncertain_not_committed", 2, false, "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local := testLocalStore(t, 1<<20)
			store := &countedLocalTaskStore{}
			svc := localTestTaskService(store, local, nil)
			owner := ImageTaskOwner{UserID: 1, APIKeyID: 2}
			binding, err := svc.ResolveForSubmit()
			require.NoError(t, err)
			task, err := svc.CreateBound(context.Background(), owner, binding)
			require.NoError(t, err)
			store.record.CreatedAt = time.Now().Add(-36 * time.Minute).Unix()
			store.record.ExecutionUntil = time.Now().Add(-6 * time.Minute).UnixMilli()
			before, err := svc.Get(context.Background(), owner, task.ID)
			require.NoError(t, err)
			require.Equal(t, "unknown", before.Status)
			require.Equal(t, ImageTaskStatusProcessing, store.record.Status)
			require.Equal(t, 1, store.sets)
			store.failSets = tc.fail
			store.persistOnError = tc.persist
			err = svc.CompleteBound(context.Background(), task.ID, 200, localTestResult(t, localTestPNG(t)), binding)
			if tc.fail == 1 || tc.persist {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, ErrImageTaskUnavailable)
			}
			require.Equal(t, 2, store.gets)
			require.Equal(t, 3, store.sets)
			require.Equal(t, store.attempts[1], store.attempts[2])
			require.DirExists(t, filepath.Join(local.root, task.ID))
			view, err := svc.Get(context.Background(), owner, task.ID)
			require.NoError(t, err)
			require.Equal(t, tc.wantStatus, view.Status)
			require.NoError(t, svc.CompleteBound(context.Background(), task.ID, 200, localTestResult(t, localTestPNG(t)), binding))
			require.NoError(t, svc.FailBound(context.Background(), task.ID, 504, imageTaskErrorJSON("timeout_error", "late failure"), binding))
			require.Equal(t, 1, store.claims)
			require.Equal(t, 3, store.sets)
		})
	}
}

func TestImageTaskFailureEvidenceSurvivesLostTerminalCASReply(t *testing.T) {
	for _, scenario := range []string{"normal", "retry_after_lost_reply", "redis_replay", "other_terminal_winner", "confirmation_read_unavailable"} {
		t.Run(scenario, func(t *testing.T) {
			store := &countedLocalTaskStore{}
			svc := localTestTaskService(store, testLocalStore(t, 1<<20), nil)
			binding, err := svc.ResolveForSubmit()
			require.NoError(t, err)
			owner := ImageTaskOwner{UserID: 7, APIKeyID: 9}
			task, err := svc.CreateBound(context.Background(), owner, binding)
			require.NoError(t, err)
			failure := imageTaskErrorJSON("upstream_error", "synthetic original failure")
			var reported []*ImageTaskRecord
			var stages []string
			ctx := WithImageTaskExecutionEvidence(context.Background(), &ImageTaskExecutionEvidence{
				AccountID: 42, Dispatch: "sent",
				Report: func(_ context.Context, rec *ImageTaskRecord, status int, payload json.RawMessage, stage string) {
					copy := *rec
					reported = append(reported, &copy)
					stages = append(stages, stage)
					if stage == "delivery" {
						require.Equal(t, 502, status)
						require.JSONEq(t, string(failure), string(payload))
					}
				},
			})
			switch scenario {
			case "retry_after_lost_reply":
				store.failSets, store.persistOnError = 1, true
			case "redis_replay":
				store.terminalCASReplay = true
			case "other_terminal_winner":
				store.beforeTerminalCAS = func() {
					other := *store.record
					other.Status = ImageTaskStatusCompleted
					other.HTTPStatus = 200
					at := time.Now().Unix()
					other.CompletedAt = &at
					other.ExpiresAt = at + 86400
					other.ExecutionUntil = 0
					other.Result = json.RawMessage(`{"data":[{"url":"https://image.example.test/other.png"}]}`)
					store.record = &other
				}
			case "confirmation_read_unavailable":
				store.terminalCASReplay = true
				store.confirmReadErr = errors.New("synthetic Redis confirmation read failure")
			}
			ctx = WithImageTaskFailureStage(ctx, "delivery")
			err = svc.FailBound(ctx, task.ID, 502, failure, binding)
			if scenario == "confirmation_read_unavailable" {
				require.ErrorIs(t, err, ErrImageTaskUnavailable)
				require.Equal(t, []string{"task_state"}, stages)
				store.getErr = nil
			} else {
				require.NoError(t, err)
			}
			if scenario == "normal" {
				require.Equal(t, 1, store.gets, "successful terminal CAS needs no confirmation read")
			} else {
				require.Equal(t, 2, store.gets, "one pending read and one terminal confirmation read after a lost/mismatched CAS")
			}
			before, err := svc.Get(ctx, owner, task.ID)
			require.NoError(t, err)
			if scenario == "other_terminal_winner" {
				require.Empty(t, reported)
				require.Equal(t, ImageTaskStatusCompleted, before.Status)
				require.Equal(t, "https://image.example.test/other.png", before.ImageURL)
			} else {
				require.Equal(t, ImageTaskStatusFailed, before.Status)
				require.JSONEq(t, string(failure), string(before.Error))
				require.Equal(t, "sent", store.record.Dispatch)
				require.NotNil(t, store.record.AccountID)
				require.EqualValues(t, 42, *store.record.AccountID)
				if scenario != "confirmation_read_unavailable" {
					require.Equal(t, []string{"delivery"}, stages)
					require.Equal(t, store.record, reported[0])
				}
			}
			if scenario == "retry_after_lost_reply" {
				require.Equal(t, 3, store.sets)
				require.Equal(t, store.attempts[1], store.attempts[2])
			} else {
				require.Equal(t, 2, store.sets)
			}
			writes, reports := store.sets, len(reported)
			require.NoError(t, svc.FailBound(ctx, task.ID, 504, imageTaskErrorJSON("timeout_error", "late failure"), binding))
			after, err := svc.Get(ctx, owner, task.ID)
			require.NoError(t, err)
			require.Equal(t, before, after)
			require.Equal(t, writes, store.sets)
			require.Len(t, reported, reports)
		})
	}
}

func TestLocalImageUnavailableReadAndRecordFailure(t *testing.T) {
	local := testLocalStore(t, 1<<20)
	store := &countedLocalTaskStore{}
	svc := localTestTaskService(store, local, nil)
	owner := ImageTaskOwner{UserID: 7, APIKeyID: 9}
	binding, err := svc.ResolveForSubmit()
	require.NoError(t, err)
	task, err := svc.CreateBound(context.Background(), owner, binding)
	require.NoError(t, err)
	store.getErr = errors.New("synthetic store unavailable")
	require.ErrorIs(t, svc.CompleteBound(context.Background(), task.ID, 200, localTestResult(t, localTestPNG(t)), binding), ErrImageTaskUnavailable)
	require.Equal(t, 1, store.sets)
	require.NoDirExists(t, filepath.Join(local.root, task.ID))
	store.getErr = nil
	store.claimErr = errors.New("synthetic claim failure")
	require.ErrorIs(t, svc.CompleteBound(context.Background(), task.ID, 200, localTestResult(t, localTestPNG(t)), binding), ErrImageTaskUnavailable)
	require.NoDirExists(t, filepath.Join(local.root, task.ID))
	store.claimErr = nil
	store.record.CreatedAt = time.Now().Add(-36 * time.Minute).Unix()
	store.record.ExecutionUntil = time.Now().Add(-6 * time.Minute).UnixMilli()
	view, err := svc.Get(context.Background(), owner, task.ID)
	require.NoError(t, err)
	require.Equal(t, "unknown", view.Status)
	require.Equal(t, ImageTaskStatusProcessing, store.record.Status)
	local.cleanup(time.Now().Add(2 * time.Hour))
	require.Zero(t, local.used)
}

func TestLocalImageTaskClaimPrecedesOriginalDelivery(t *testing.T) {
	local := testLocalStore(t, 1<<20)
	store := &countedLocalTaskStore{}
	data := localTestPNG(t)
	entered, resume := make(chan struct{}), make(chan struct{})
	var resumeOnce sync.Once
	t.Cleanup(func() { resumeOnce.Do(func() { close(resume) }) })
	client := &http.Client{Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		close(entered)
		<-resume
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"image/png"}}, Body: io.NopCloser(bytes.NewReader(data))}, nil
	})}
	svc := localTestTaskService(store, local, client)
	ctx := context.Background()
	owner := ImageTaskOwner{UserID: 1, APIKeyID: 2}
	binding, err := svc.ResolveForSubmit()
	require.NoError(t, err)
	task, err := svc.CreateBound(ctx, owner, binding)
	require.NoError(t, err)
	result := json.RawMessage(`{"data":[{"url":"https://upstream.example.test/original.png"}]}`)
	done := make(chan error, 1)
	go func() { done <- svc.CompleteBound(ctx, task.ID, 200, result, binding) }()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("delivery did not begin: %v", err)
	case <-time.After(time.Second * 5):
		t.Fatal("delivery did not begin")
	}
	require.NotEmpty(t, store.record.UploadClaim)
	require.NoError(t, svc.CompleteBound(ctx, task.ID, 200, result, binding))
	require.NoError(t, svc.FailBound(ctx, task.ID, 504, imageTaskErrorJSON("timeout_error", "late failure"), binding))
	pending, err := svc.Get(ctx, owner, task.ID)
	require.NoError(t, err)
	require.Equal(t, ImageTaskStatusProcessing, pending.Status)
	resumeOnce.Do(func() { close(resume) })
	require.NoError(t, <-done)
	completed, err := svc.Get(ctx, owner, task.ID)
	require.NoError(t, err)
	require.Equal(t, ImageTaskStatusCompleted, completed.Status)
	require.Equal(t, 1, store.claims)
	require.Equal(t, 2, store.sets)
	require.Equal(t, int64(len(data)), local.used)
}

func TestLocalImageTaskShortResultTTLRetainsPhysicalDeadline(t *testing.T) {
	local := testLocalStore(t, 1<<20)
	store := &countedLocalTaskStore{}
	svc := localTestTaskService(store, local, nil)
	svc.resultTTL = 7 * time.Minute
	ctx := context.Background()
	owner := ImageTaskOwner{UserID: 1, APIKeyID: 2}
	binding, err := svc.ResolveForSubmit()
	require.NoError(t, err)
	task, err := svc.CreateBound(ctx, owner, binding)
	require.NoError(t, err)
	require.NoError(t, svc.CompleteBound(ctx, task.ID, 200, localTestResult(t, localTestPNG(t)), binding))
	view, err := svc.Get(ctx, owner, task.ID)
	require.NoError(t, err)
	require.Equal(t, *view.CompletedAt+420, view.ExpiresAt)
	require.Equal(t, *view.CompletedAt+3600, view.ResultExpiresAt)
	token := localTestToken(t, view.ImageURL)
	download, err := svc.OpenLocalResult(ctx, task.ID, "0", token)
	require.NoError(t, err)
	require.NoError(t, download.Reader.Close())
	store.record = nil // The metadata key has expired, as it does in Redis.
	_, err = svc.OpenLocalResult(ctx, task.ID, "0", token)
	require.ErrorIs(t, err, ErrImageTaskNotFound)
	local.cleanup(time.Unix(view.ExpiresAt, 0))
	require.DirExists(t, filepath.Join(local.root, task.ID))
	local.cleanup(time.Unix(view.ResultExpiresAt, 0))
	require.NoDirExists(t, filepath.Join(local.root, task.ID))
}

func TestLocalImageStoreRejectsUnexpectedDirectoryEntries(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "local")
	require.NoError(t, os.Mkdir(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "other-data"), []byte("unrelated"), 0o600))
	_, err := NewLocalImageStore(dir, "https://api.example.test", 1<<20)
	require.Error(t, err)
	require.FileExists(t, filepath.Join(dir, "other-data"))
	_, err = NewLocalImageStore(filepath.Join(t.TempDir(), "invalid"), "http://api.example.test", 1<<20)
	require.Error(t, err)
}

func TestLocalImageSyntheticStorageWriteAndReadLatency(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 1200, 1200))
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 128
	}
	var output bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.NoCompression}
	require.NoError(t, encoder.Encode(&output, img))
	data := output.Bytes()
	s := testLocalStore(t, 128<<20)
	var writeTimes, readTimes []time.Duration
	for i := 0; i < 7; i++ {
		w := &localImageWriter{store: s, id: "imgtask_" + fmt.Sprintf("%032x", i+1)}
		start := time.Now()
		_, err := w.Save(context.Background(), "", "image/png", data)
		require.NoError(t, err)
		at := time.Now().UTC().Truncate(time.Second)
		require.NoError(t, w.complete(at))
		w.end()
		writeTimes = append(writeTimes, time.Since(start))
		start = time.Now()
		d, err := s.openResult(w.id, 0, w.refs[0], at.Add(localImageRetention).Unix())
		require.NoError(t, err)
		got, err := io.ReadAll(d.Reader)
		require.NoError(t, err)
		require.NoError(t, d.Reader.Close())
		readTimes = append(readTimes, time.Since(start))
		require.Equal(t, data, got)
	}
	for _, sample := range []struct {
		name   string
		values []time.Duration
	}{{"local write+finalize", writeTimes}, {"local open+read", readTimes}} {
		sort.Slice(sample.values, func(i, j int) bool { return sample.values[i] < sample.values[j] })
		t.Logf("%s synthetic bytes=%d samples=%d P50=%s P95=%s", sample.name, len(data), len(sample.values), sample.values[3], sample.values[6])
	}
}

func TestLocalImageCompletionBudgetStopsRecordRetry(t *testing.T) {
	local := testLocalStore(t, 1<<20)
	store := &countedLocalTaskStore{}
	svc := localTestTaskService(store, local, nil)
	owner := ImageTaskOwner{UserID: 7, APIKeyID: 9}
	binding, err := svc.ResolveForSubmit()
	require.NoError(t, err)
	task, err := svc.CreateBound(context.Background(), owner, binding)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store.failSets = 1
	store.cancelOnFailure = cancel
	require.ErrorIs(t, svc.CompleteBound(ctx, task.ID, 200, localTestResult(t, localTestPNG(t)), binding), ErrImageTaskUnavailable)
	require.Equal(t, 2, store.sets)
	require.Equal(t, 1, store.gets)
	require.Equal(t, ImageTaskStatusProcessing, store.record.Status)
	require.DirExists(t, filepath.Join(local.root, task.ID))
}

func TestLocalImageStoreStartupCleansExpiredAndCountsLiveFiles(t *testing.T) {
	s := testLocalStore(t, 1<<20)
	data := localTestPNG(t)
	live := &localImageWriter{store: s, id: "imgtask_" + strings.Repeat("a", 32)}
	expired := &localImageWriter{store: s, id: "imgtask_" + strings.Repeat("b", 32)}
	for _, w := range []*localImageWriter{live, expired} {
		_, err := w.Save(context.Background(), "", "image/png", data)
		require.NoError(t, err)
		w.end()
	}
	require.NoError(t, expired.complete(time.Now().Add(-2*time.Hour)))
	s.Stop()
	s2, err := NewLocalImageStore(s.root, s.baseURL, s.maxBytes)
	require.NoError(t, err)
	t.Cleanup(s2.Stop)
	require.DirExists(t, filepath.Join(s.root, live.id))
	require.NoDirExists(t, filepath.Join(s.root, expired.id))
	require.Equal(t, int64(len(data)), s2.used)
}

func TestLocalImageFailedCleanupKeepsOriginalQuotaUntilComplete(t *testing.T) {
	data := localTestPNG(t)
	s := testLocalStore(t, int64(2*len(data)))
	w := &localImageWriter{store: s, id: "imgtask_" + strings.Repeat("c", 32)}
	for i := 0; i < 2; i++ {
		_, err := w.Save(context.Background(), "", "image/png", data)
		require.NoError(t, err)
	}
	w.end()
	dir := filepath.Join(s.root, w.id)
	// Model a partially removed directory and a remaining filesystem
	// problem. The original accounting must survive a failed cleanup
	// rather than being decremented based on the remaining file sizes.
	require.NoError(t, os.Remove(filepath.Join(dir, "0.png")))
	blocker := filepath.Join(dir, "unexpected")
	require.NoError(t, os.Mkdir(blocker, 0o700))
	expiry := time.Now().Add(2 * time.Hour)
	s.cleanup(expiry)
	require.Equal(t, int64(2*len(data)), s.used)
	require.True(t, s.dirs[w.id].cleanupPending)
	require.False(t, s.available())
	require.FileExists(t, filepath.Join(dir, "1.png"))
	require.DirExists(t, blocker)
	require.NoError(t, os.Remove(blocker))
	s.cleanup(expiry.Add(time.Minute))
	require.NoDirExists(t, dir)
	require.Zero(t, s.used)
	require.True(t, s.available())
}

func TestLocalImageWriteRefusesUnavailableTaskDirectory(t *testing.T) {
	data := localTestPNG(t)
	s := testLocalStore(t, 1<<20)
	w := &localImageWriter{store: s, id: "imgtask_" + strings.Repeat("d", 32)}
	require.NoError(t, w.start())
	dir := filepath.Join(s.root, w.id)
	require.NoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	_, err := w.Save(context.Background(), "", "image/png", data)
	require.ErrorIs(t, err, errLocalImageUnavailable)
	require.Empty(t, w.refs)
	require.Zero(t, s.used)
	require.NoFileExists(t, filepath.Join(dir, "0.png"))
	require.NoError(t, os.Chmod(dir, 0o700))
	w.end()
	s.cleanup(time.Now().Add(2 * time.Hour))
	require.NoDirExists(t, dir)
	require.Zero(t, s.used)
}

func TestLocalImageStoreRejectsLinkedOrInvalidFiles(t *testing.T) {
	data := localTestPNG(t)
	s := testLocalStore(t, 1<<20)
	w := &localImageWriter{store: s, id: "imgtask_" + strings.Repeat("e", 32)}
	_, err := w.Save(context.Background(), "", "image/png", data)
	require.NoError(t, err)
	w.end()
	ref := w.refs[0]
	path := filepath.Join(s.root, ref.Key)
	require.NoError(t, os.Chmod(path, 0o644))
	_, err = s.openResult(w.id, 0, ref, time.Now().Add(time.Hour).Unix())
	require.ErrorIs(t, err, errLocalImageUnavailable)
	require.NoError(t, os.Chmod(path, 0o600))
	s.Stop()
	// A configured directory must be a real private directory, not an alias.
	alias := filepath.Join(t.TempDir(), "directory-link")
	require.NoError(t, os.Symlink(s.root, alias))
	_, err = NewLocalImageStore(alias, s.baseURL, s.maxBytes)
	require.Error(t, err)
	require.FileExists(t, path)
}

func TestLocalImageStoreRejectsNonImageExtensionInTaskDirectory(t *testing.T) {
	s := testLocalStore(t, 1<<20)
	id := "imgtask_" + strings.Repeat("a", 32)
	dir := filepath.Join(s.root, id)
	require.NoError(t, os.Mkdir(dir, 0o700))
	foreign := filepath.Join(dir, "0.db")
	require.NoError(t, os.WriteFile(foreign, []byte("unrelated"), 0o600))
	_, err := s.taskFiles(id)
	require.Error(t, err)
	s.Stop()
	_, err = NewLocalImageStore(s.root, s.baseURL, s.maxBytes)
	require.Error(t, err)
	require.FileExists(t, foreign)
}

func TestLocalImageStoreRecognizesOriginalAVIFAfterRestart(t *testing.T) {
	s := testLocalStore(t, 1<<20)
	original, err := os.ReadFile("../pkg/imagecontent/testdata/avif.avif")
	require.NoError(t, err)
	writer := &localImageWriter{store: s, id: "imgtask_" + strings.Repeat("b", 32)}
	_, err = writer.Save(context.Background(), "", "image/png", original)
	require.NoError(t, err)
	writer.end()
	require.Len(t, writer.refs, 1)
	require.Equal(t, "image/avif", writer.refs[0].ContentType)
	s.Stop()
	reopened, err := NewLocalImageStore(s.root, s.baseURL, s.maxBytes)
	require.NoError(t, err)
	t.Cleanup(reopened.Stop)
	require.Equal(t, int64(len(original)), reopened.used)
	download, err := reopened.openResult(writer.id, 0, writer.refs[0], time.Now().Add(time.Hour).Unix())
	require.NoError(t, err)
	actual, err := io.ReadAll(download.Reader)
	require.NoError(t, err)
	require.NoError(t, download.Reader.Close())
	require.Equal(t, original, actual)
	reopened.cleanup(time.Now().Add(2 * time.Hour))
	require.Zero(t, reopened.used)
}
