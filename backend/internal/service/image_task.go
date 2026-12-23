package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

const (
	ImageTaskStatusProcessing = "processing"
	ImageTaskStatusCompleted  = "completed"
	ImageTaskStatusFailed     = "failed"

	imageTaskStorageGeminiS3         = "gemini_s3"
	defaultImageTaskTTL              = 24 * time.Hour
	defaultImageTaskExecutionTimeout = 30 * time.Minute
)

var (
	ErrGeminiSVGDownloadUnavailable = infraerrors.New(http.StatusServiceUnavailable, "IMAGE_RESULT_UNAVAILABLE", "The original SVG requires a separate HTTPS download address")
	ErrImageTasksDisabled           = infraerrors.New(http.StatusNotFound, "not_found_error", "async image tasks are not enabled")
	ErrImageResultExpired           = infraerrors.New(http.StatusGone, "image_result_expired", "image result has expired")
	ErrImageResultUnavailable       = infraerrors.New(http.StatusServiceUnavailable, "image_result_unavailable", "image result is temporarily unavailable; retry the original link before it expires")
	ErrImageTaskNotFound            = infraerrors.New(http.StatusNotFound, "IMAGE_TASK_NOT_FOUND", "image task not found")
	ErrImageTaskForbidden           = infraerrors.New(http.StatusForbidden, "IMAGE_TASK_FORBIDDEN", "image task does not belong to this API key")
	ErrImageTaskHandover            = infraerrors.New(http.StatusServiceUnavailable, "IMAGE_TASK_HANDOVER", "服务正在升级，旧进程仍未退出，本地存储的异步生图暂缓受理；本次未生成、未扣费，请稍后重试。")
	ErrImageTaskUnavailable         = infraerrors.New(http.StatusServiceUnavailable, "IMAGE_TASK_UNAVAILABLE", "image task storage is unavailable")
)

// ImageTaskRecord is the private Redis representation of an asynchronous image
// request. Ownership fields are intentionally omitted from the public view.
type ImageTaskRecord struct {
	AccountID        *int64                `json:"account_id,omitempty"`
	Dispatch         string                `json:"dispatch,omitempty"`
	ID               string                `json:"id"`
	UserID           int64                 `json:"user_id"`
	APIKeyID         int64                 `json:"api_key_id"`
	Status           string                `json:"status"`
	HTTPStatus       int                   `json:"http_status,omitempty"`
	Result           json.RawMessage       `json:"result,omitempty"`
	Error            json.RawMessage       `json:"error,omitempty"`
	CreatedAt        int64                 `json:"created_at"`
	CompletedAt      *int64                `json:"completed_at,omitempty"`
	ExpiresAt        int64                 `json:"expires_at"`
	LocalDirectoryID string                `json:"local_directory_id,omitempty"`
	StorageKind      string                `json:"storage_kind,omitempty"`
	LocalResults     []LocalImageReference `json:"local_results,omitempty"`
	ResultExpiresAt  int64                 `json:"result_expires_at,omitempty"`
	ExecutionUntil   int64                 `json:"execution_until,omitempty"`
	// An upload claim is private. Readers see processing until its owner publishes
	// a terminal record. Never re-upload after a lost response.
	UploadClaim string `json:"upload_claim,omitempty"`
	UploadUntil int64  `json:"upload_until,omitempty"`
}

// ImageTask is the API-safe task representation returned to callers.
type ImageTask struct {
	ID                 string          `json:"id"`
	TaskID             string          `json:"task_id"`
	Object             string          `json:"object"`
	Status             string          `json:"status"`
	HTTPStatus         int             `json:"http_status,omitempty"`
	ImageURL           string          `json:"image_url,omitempty"`
	Result             json.RawMessage `json:"result,omitempty"`
	Error              json.RawMessage `json:"error,omitempty"`
	CreatedAt          int64           `json:"created_at"`
	CompletedAt        *int64          `json:"completed_at,omitempty"`
	ExpiresAt          int64           `json:"expires_at"`
	ResultExpiresAt    int64           `json:"result_expires_at,omitempty"`
	ReferenceExpiresAt int64           `json:"reference_expires_at,omitempty"`
}

type ImageTaskOwner struct {
	UserID   int64
	APIKeyID int64
}

type ImageTaskStore interface {
	// CompareAndSwap must not recreate an expired record. A zero ttl
	// preserves the existing retention during the upload claim.
	CompareAndSwap(ctx context.Context, before, after *ImageTaskRecord, ttl time.Duration) (bool, error)
	Save(ctx context.Context, task *ImageTaskRecord, ttl time.Duration) error
	Get(ctx context.Context, id string) (*ImageTaskRecord, error)
}

// ImageStorageResolver reports the currently effective object-storage binding.
// It exists so the async image feature can be switched on and off from the admin
// UI without a restart: the wiring below is fixed at startup, but the answer to
// "is object storage configured right now" is re-read (and cached) per call.
type ImageStorageResolver func() (uploader *ImageResultUploader, enabled bool)

// ImageTaskBinding captures the effective uploader at acceptance. Already
// accepted work keeps its binding even if an administrator disables submissions.
type ImageTaskBinding struct {
	uploader         *ImageResultUploader
	release          func()
	gemini           bool
	downloadHost     string
	requestHost      string
	frontendURL      string
	downloadStrategy *imageTaskDownloadStrategy
}

// ForOriginalDelivery captures per-task policy before the async callback is
// formed. The gateway can defer an enabled account's download to completion.
func (b ImageTaskBinding) ForOriginalDelivery(requestHost, frontendURL string) ImageTaskBinding {
	b.requestHost, b.frontendURL = requestHost, frontendURL
	if b.IsLocal() || (b.uploader != nil && b.uploader.storage != nil) {
		b.downloadStrategy = &imageTaskDownloadStrategy{}
	}
	return b
}

func (b ImageTaskBinding) WithOriginalDeliveryContext(ctx context.Context) context.Context {
	if b.downloadStrategy == nil {
		return ctx
	}
	return context.WithValue(ctx, imageTaskDownloadContextKey{}, b.downloadStrategy)
}

func (b ImageTaskBinding) originalUploader() ImageResultUploader {
	uploader := *b.uploader
	uploader.requestHost, uploader.frontendURL = b.requestHost, b.frontendURL
	if b.downloadStrategy != nil {
		uploader.accountDownload = b.downloadStrategy.fetch
	}
	return uploader
}

func (b ImageTaskBinding) Release() {
	if b.release != nil {
		b.release()
	}
}

func (b ImageTaskBinding) IsLocal() bool {
	return b.uploader != nil && b.uploader.localStore != nil
}

type ImageTaskService struct {
	resolveSubmission func() (ImageTaskBinding, error)
	localStore        *LocalImageStore
	lookupLocalStore  func(string) *LocalImageStore
	store             ImageTaskStore
	uploader          *ImageResultUploader
	enabled           bool
	resolve           ImageStorageResolver
	ttl               time.Duration
	resultTTL         time.Duration
	executionTimeout  time.Duration
}

func NewImageTaskService(store ImageTaskStore) *ImageTaskService {
	return NewImageTaskServiceWithOptions(store, defaultImageTaskTTL, defaultImageTaskExecutionTimeout)
}

func NewImageTaskServiceWithOptions(store ImageTaskStore, ttl, executionTimeout time.Duration) *ImageTaskService {
	return NewImageTaskServiceWithResultTTL(store, ttl, executionTimeout, ttl)
}

func NewImageTaskServiceWithResultTTL(store ImageTaskStore, ttl, executionTimeout, resultTTL time.Duration) *ImageTaskService {
	if ttl <= 0 {
		ttl = defaultImageTaskTTL
	}
	if resultTTL <= 0 {
		resultTTL = defaultImageTaskTTL
	}
	if executionTimeout <= 0 {
		executionTimeout = defaultImageTaskExecutionTimeout
	}
	return &ImageTaskService{store: store, ttl: ttl, resultTTL: resultTTL, executionTimeout: executionTimeout}
}

// NewImageTaskServiceWithUploader 构造一个已启用的图片任务服务：结果会先经 uploader
// 转存到对象存储再落 Redis。uploader 为 nil 时不做转存（仅用于测试）。
func NewImageTaskServiceWithUploader(store ImageTaskStore, uploader *ImageResultUploader, ttl, executionTimeout time.Duration) *ImageTaskService {
	s := NewImageTaskServiceWithOptions(store, ttl, executionTimeout)
	s.uploader = uploader
	s.enabled = true
	return s
}

// NewImageTaskServiceWithResolver 构造一个由 resolver 决定启用状态的服务：
// 开关与凭证来自后台设置，保存后立即生效，无需重启。
func NewImageTaskServiceWithResolver(store ImageTaskStore, resolve ImageStorageResolver, ttl, executionTimeout time.Duration) *ImageTaskService {
	s := NewImageTaskServiceWithOptions(store, ttl, executionTimeout)
	s.resolve = resolve
	return s
}

func NewImageTaskServiceWithResolverAndResultTTL(store ImageTaskStore, resolve ImageStorageResolver, ttl, executionTimeout, resultTTL time.Duration) *ImageTaskService {
	s := NewImageTaskServiceWithResultTTL(store, ttl, executionTimeout, resultTTL)
	s.resolve = resolve
	return s
}

// current 返回当前生效的 uploader 与启用状态。
// 注入了 resolver 时以 resolver 为准（后台设置可热切换），否则回落到构造时固定的值。
func (s *ImageTaskService) current() (*ImageResultUploader, bool) {
	if s == nil {
		return nil, false
	}
	if s.resolve != nil {
		return s.resolve()
	}
	return s.uploader, s.enabled
}

// Enabled 表示异步图片任务功能是否可用（总开关 + 凭证齐全）。
// 关闭时 handler 直接返回 404，不创建任务、不写 Redis。
func (s *ImageTaskService) Enabled() bool {
	if s == nil || s.store == nil {
		return false
	}
	_, enabled := s.current()
	return enabled
}

func (s *ImageTaskService) ResolveForSubmit() (ImageTaskBinding, error) {
	if s == nil || s.store == nil {
		return ImageTaskBinding{}, ErrImageTasksDisabled
	}
	var binding ImageTaskBinding
	if s.resolveSubmission != nil {
		var err error
		binding, err = s.resolveSubmission()
		if err != nil {
			return ImageTaskBinding{}, err
		}
	} else {
		uploader, enabled := s.current()
		if !enabled {
			return ImageTaskBinding{}, ErrImageTasksDisabled
		}
		binding = ImageTaskBinding{uploader: uploader}
	}
	if binding.IsLocal() && !binding.uploader.localStore.available() {
		binding.Release()
		return ImageTaskBinding{}, ErrImageTaskUnavailable
	}
	return binding, nil
}

// Pollable 表示已创建的任务能否被查询。
// 比 Enabled 弱：只要 store 可用即可，从而在功能被关掉后仍能取回进行中的任务结果。
func (s *ImageTaskService) Pollable() bool {
	return s != nil && s.store != nil
}

func (s *ImageTaskService) ExecutionTimeout() time.Duration {
	if s == nil || s.executionTimeout <= 0 {
		return defaultImageTaskExecutionTimeout
	}
	return s.executionTimeout
}

func (s *ImageTaskService) Create(ctx context.Context, owner ImageTaskOwner) (*ImageTask, error) {
	return s.CreateBound(ctx, owner, ImageTaskBinding{})
}

func (s *ImageTaskService) CreateBound(ctx context.Context, owner ImageTaskOwner, binding ImageTaskBinding) (*ImageTask, error) {
	if s == nil || s.store == nil {
		return nil, ErrImageTaskUnavailable
	}
	now := time.Now().UTC()
	task := &ImageTaskRecord{
		ExecutionUntil: now.Add(s.ExecutionTimeout()).UnixMilli(),
		ID:             "imgtask_" + strings.ReplaceAll(uuid.NewString(), "-", ""),
		UserID:         owner.UserID,
		APIKeyID:       owner.APIKeyID,
		Status:         ImageTaskStatusProcessing,
		CreatedAt:      now.Unix(),
		ExpiresAt:      now.Add(s.ttl).Unix(),
	}
	if binding.IsLocal() {
		task.StorageKind = "local"
	} else if binding.IsGemini() {
		task.StorageKind = imageTaskStorageGeminiS3
	}
	if err := s.store.Save(ctx, task, s.ttl); err != nil {
		return nil, ErrImageTaskUnavailable.WithCause(err)
	}
	return imageTaskToPublic(task, false), nil
}

func (s *ImageTaskService) Get(ctx context.Context, owner ImageTaskOwner, id string) (*ImageTask, error) {
	if s == nil || s.store == nil {
		return nil, ErrImageTaskUnavailable
	}
	task, err := s.store.Get(ctx, strings.TrimSpace(id))
	if err != nil {
		if errors.Is(err, ErrImageTaskNotFound) {
			return nil, ErrImageTaskNotFound
		}
		return nil, ErrImageTaskUnavailable.WithCause(err)
	}
	if task.UserID != owner.UserID || task.APIKeyID != owner.APIKeyID {
		// Do not reveal whether a random task ID exists for another caller.
		return nil, ErrImageTaskNotFound
	}
	if task.uncertainDelivery() {
		view := imageTaskToPublic(task, httputil.RequestBodyMemoryEnabled(ctx))
		deadline := task.ExecutionUntil
		if deadline == 0 {
			deadline = (task.CreatedAt + int64(defaultImageTaskExecutionTimeout/time.Second)) * 1000
		}
		if task.Status == ImageTaskStatusProcessing && time.Now().UnixMilli() >= deadline+int64((5*time.Minute)/time.Millisecond) {
			view.Status = "unknown"
			view.Error = imageTaskErrorJSON("result_unknown", "The final result of the original task is not confirmed; do not resubmit the generation.")
		}
		return view, nil
	}
	if task.expired() {
		// Time out abandoned ordinary work only after verifying ownership.
		// This never authorizes a second model execution.
		if err := s.timeout(ctx, task); err != nil {
			return nil, err
		}
		task, err = s.store.Get(ctx, task.ID)
		if err != nil {
			return nil, imageTaskStoreError(err)
		}
		if task.UserID != owner.UserID || task.APIKeyID != owner.APIKeyID {
			return nil, ErrImageTaskNotFound
		}
	}
	return imageTaskToPublic(task, httputil.RequestBodyMemoryEnabled(ctx)), nil
}

func (task *ImageTaskRecord) uncertainDelivery() bool {
	return task.StorageKind == "local" || task.StorageKind == imageTaskStorageGeminiS3
}

func (task *ImageTaskRecord) expired() bool {
	until := task.ExecutionUntil
	if task.UploadClaim != "" {
		until = task.UploadUntil
	}
	return !task.uncertainDelivery() && task.Status == ImageTaskStatusProcessing && until > 0 && time.Now().UnixMilli() >= until
}

func (s *ImageTaskService) timeout(ctx context.Context, task *ImageTaskRecord) error {
	return s.finish(ctx, task, ImageTaskStatusFailed, http.StatusGatewayTimeout, nil, imageTaskErrorJSON("timeout_error", "image task timed out"))
}

func (s *ImageTaskService) Complete(ctx context.Context, id string, statusCode int, result json.RawMessage) error {
	task, err := s.pending(ctx, id)
	if task == nil || err != nil {
		return err
	}
	if !json.Valid(result) {
		return s.finish(ctx, task, ImageTaskStatusFailed, http.StatusBadGateway, nil, imageTaskErrorJSON("api_error", "upstream returned a non-JSON image response"))
	}
	uploader, enabled := s.current()
	if s.resolve != nil && (!enabled || uploader == nil) {
		return s.finish(ctx, task, ImageTaskStatusFailed, http.StatusServiceUnavailable, nil, imageTaskErrorJSON("api_error", "image storage unavailable"))
	}
	return s.completeBound(ctx, task, statusCode, result, ImageTaskBinding{uploader: uploader})
}

func (s *ImageTaskService) CompleteBound(ctx context.Context, id string, statusCode int, result json.RawMessage, binding ImageTaskBinding) error {
	task, err := s.pending(ctx, id)
	if task == nil || err != nil {
		return err
	}
	return s.completeBound(ctx, task, statusCode, result, binding)
}

func (s *ImageTaskService) completeBound(ctx context.Context, task *ImageTaskRecord, statusCode int, result json.RawMessage, binding ImageTaskBinding) error {
	if binding.IsLocal() {
		return s.completeLocal(ctx, task, statusCode, result, binding)
	}
	if !json.Valid(result) {
		return s.finish(ctx, task, ImageTaskStatusFailed, http.StatusBadGateway, nil, imageTaskErrorJSON("api_error", "upstream returned a non-JSON image response"))
	}
	if binding.uploader != nil {
		uploadCtx, cancel := context.WithTimeout(ctx, s.ExecutionTimeout())
		defer cancel()
		claim, err := s.claimUpload(uploadCtx, task)
		if claim == nil || err != nil {
			return err
		}
		task = claim
		uploader := binding.originalUploader()
		rewritten, err := uploader.Rewrite(uploadCtx, task.ID, result)
		if err != nil {
			reason := safeImageOriginalError(err)
			logger.L().Error("image_task.offload_failed", zap.String("task_id", task.ID), zap.String("reason", reason))
			return s.finish(WithImageTaskFailureStage(ctx, "delivery"), task, ImageTaskStatusFailed, http.StatusBadGateway, nil, imageTaskErrorJSON("api_error", "failed to store generated image to object storage: "+reason+"; do not resubmit the generation."))
		}
		if task.expired() {
			return s.timeout(ctx, task)
		}
		if firstImageTaskURL(rewritten) == "" {
			return s.finish(ctx, task, ImageTaskStatusFailed, http.StatusBadGateway, nil, imageTaskErrorJSON("api_error", "image storage returned no image"))
		}
		result = rewritten
	}
	return s.finish(ctx, task, ImageTaskStatusCompleted, statusCode, result, nil)
}

func reportImageTaskStateFailure(ctx context.Context, id string) {
	ReportImageTaskFailure(ctx, id, http.StatusInternalServerError, imageTaskErrorJSON("result_unknown", "The image task state could not be saved; the final result is not confirmed."), "task_state")
}

func imageTaskStoreError(err error) error {
	if errors.Is(err, ErrImageTaskNotFound) {
		return ErrImageTaskNotFound
	}
	return ErrImageTaskUnavailable.WithCause(err)
}

func (s *ImageTaskService) pending(ctx context.Context, id string) (*ImageTaskRecord, error) {
	if s == nil || s.store == nil {
		return nil, ErrImageTaskUnavailable
	}
	task, err := s.store.Get(ctx, id)
	if err != nil {
		reportImageTaskStateFailure(ctx, id)
		return nil, imageTaskStoreError(err)
	}
	if task.expired() {
		return nil, s.timeout(ctx, task)
	}
	if task.Status != ImageTaskStatusProcessing || task.UploadClaim != "" {
		return nil, nil
	}
	return task, nil
}

// Acquire ownership before creating deterministic S3 objects or local files.
// The existing task TTL is retained by the compare-and-swap operation.
func (s *ImageTaskService) claimUpload(ctx context.Context, task *ImageTaskRecord) (*ImageTaskRecord, error) {
	claim := *task
	claim.UploadClaim = uuid.NewString()
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(s.ExecutionTimeout())
	}
	claim.UploadUntil = deadline.UnixMilli()
	won, err := s.store.CompareAndSwap(ctx, task, &claim, 0)
	if err != nil {
		reportImageTaskStateFailure(ctx, task.ID)
		return nil, imageTaskStoreError(err)
	}
	if !won {
		return nil, nil
	}
	return &claim, nil
}

func (s *ImageTaskService) Fail(ctx context.Context, id string, statusCode int, taskErr json.RawMessage) error {
	task, err := s.pending(ctx, id)
	if task == nil || err != nil {
		return err
	}
	if !json.Valid(taskErr) {
		taskErr = imageTaskErrorJSON("api_error", "image generation failed")
	}
	return s.finish(ctx, task, ImageTaskStatusFailed, statusCode, nil, taskErr)
}

func (s *ImageTaskService) finish(ctx context.Context, task *ImageTaskRecord, status string, statusCode int, result, taskErr json.RawMessage) error {
	return s.finishRecord(ctx, task, status, statusCode, result, taskErr, time.Time{}, nil, "", false)
}

func (s *ImageTaskService) finishRecord(ctx context.Context, task *ImageTaskRecord, status string, statusCode int, result, taskErr json.RawMessage, at time.Time, refs []LocalImageReference, directoryID string, retry bool) (finishErr error) {
	evidence := ImageTaskEvidence(ctx)
	if evidence != nil {
		defer func() {
			if finishErr != nil {
				reportImageTaskStateFailure(ctx, task.ID)
			}
		}()
	}
	next := *task
	now := at
	if now.IsZero() {
		now = time.Now().UTC()
	}
	completedAt := now.Unix()
	next.UploadClaim, next.UploadUntil, next.ExecutionUntil = "", 0, 0
	next.Status, next.HTTPStatus = status, statusCode
	next.Result, next.Error = result, taskErr
	if status == ImageTaskStatusFailed && evidence != nil {
		if evidence.Capture != nil {
			evidence.Capture()
		}
		next.Dispatch = evidence.Dispatch
		if evidence.AccountID > 0 && (evidence.Dispatch != "not_sent" || evidence.AuthFailure) {
			accountID := evidence.AccountID
			next.AccountID = &accountID
		}
	}
	next.CompletedAt = &completedAt
	next.ExpiresAt = now.Add(s.resultTTL).Unix()
	if refs != nil {
		next.LocalResults = refs
		next.LocalDirectoryID = directoryID
		next.ResultExpiresAt = now.Add(localImageRetention).Unix()
	}
	if retry && ctx.Err() != nil {
		return ErrImageTaskUnavailable.WithCause(ctx.Err())
	}
	won, err := s.store.CompareAndSwap(ctx, task, &next, s.resultTTL)
	if err != nil {
		if !retry || errors.Is(err, ErrImageTaskNotFound) {
			return imageTaskStoreError(err)
		}
		timer := time.NewTimer(time.Second)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ErrImageTaskUnavailable.WithCause(ctx.Err())
		case <-timer.C:
		}
		if ctx.Err() != nil {
			return ErrImageTaskUnavailable.WithCause(ctx.Err())
		}
		won, err = s.store.CompareAndSwap(ctx, task, &next, s.resultTTL)
		if err != nil {
			return imageTaskStoreError(err)
		}
	}
	if status == ImageTaskStatusFailed && evidence != nil && evidence.Report != nil {
		if !won {
			// A successful terminal CAS can lose its reply, including during an
			// automatic Redis retry. Confirm the exact attempted record before
			// reporting this failure. Do not write or renew the terminal record.
			current, err := s.store.Get(ctx, task.ID)
			if err != nil {
				return imageTaskStoreError(err)
			}
			currentJSON, err := json.Marshal(current)
			if err != nil {
				return imageTaskStoreError(err)
			}
			nextJSON, err := json.Marshal(&next)
			if err != nil {
				return imageTaskStoreError(err)
			}
			won = bytes.Equal(currentJSON, nextJSON)
		}
		if won {
			evidence.Report(ctx, &next, statusCode, taskErr, ImageTaskFailureStage(ctx))
		}
	}
	return nil
}

func imageTaskToPublic(task *ImageTaskRecord, referenceEnabled bool) *ImageTask {
	if task == nil {
		return nil
	}
	items := imageTaskResultItems(task.Result)
	view := &ImageTask{
		ID:              task.ID,
		TaskID:          task.ID,
		Object:          "image.generation.task",
		Status:          task.Status,
		HTTPStatus:      task.HTTPStatus,
		ImageURL:        firstImageTaskResultURL(items),
		Result:          task.Result,
		Error:           task.Error,
		CreatedAt:       task.CreatedAt,
		CompletedAt:     task.CompletedAt,
		ExpiresAt:       task.ExpiresAt,
		ResultExpiresAt: task.ResultExpiresAt,
	}
	if referenceEnabled {
		view.ReferenceExpiresAt = imageTaskReferenceExpiry(task, items)
	}
	return view
}

func firstImageTaskURL(result json.RawMessage) string {
	return firstImageTaskResultURL(imageTaskResultItems(result))
}

func firstImageTaskResultURL(items []imageTaskResultItem) string {
	if len(items) == 0 {
		return ""
	}
	return strings.TrimSpace(items[0].URL)
}

func imageTaskErrorJSON(errorType, message string) json.RawMessage {
	data, _ := json.Marshal(map[string]string{"type": errorType, "message": message})
	return data
}

// FailBound records the outcome of an already accepted task. Local completion
// retries only the final record write, never the upstream request.
func (s *ImageTaskService) FailBound(ctx context.Context, id string, statusCode int, taskErr json.RawMessage, binding ImageTaskBinding) error {
	if !binding.IsLocal() && !binding.IsGemini() {
		return s.Fail(ctx, id, statusCode, taskErr)
	}
	task, err := s.pending(ctx, id)
	if task == nil || err != nil {
		return err
	}
	return s.finishRecord(ctx, task, ImageTaskStatusFailed, statusCode, nil, taskErr, time.Now().UTC(), nil, "", true)
}

func safeImageOriginalError(err error) string {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return "could not obtain usable image bytes (network or URL policy)"
	}
	return RedactGeminiImageTaskError(strings.ReplaceAll(err.Error(), "b64_json", "base64 image data"))
}

func (s *ImageTaskService) completeLocal(ctx context.Context, task *ImageTaskRecord, statusCode int, result json.RawMessage, binding ImageTaskBinding) error {
	id := task.ID
	fail := func(code, message string) error {
		failCtx := ctx
		if code == "image_result_unavailable" {
			failCtx = WithImageTaskFailureStage(ctx, "delivery")
		}
		return s.finishRecord(failCtx, task, ImageTaskStatusFailed, http.StatusBadGateway, nil, imageTaskErrorJSON(code, message), time.Now().UTC(), nil, "", true)
	}
	if statusCode < 200 || statusCode >= 300 {
		return fail("result_unknown", "The original response did not contain a confirmed image; do not resubmit.")
	}
	writer := &localImageWriter{store: binding.uploader.localStore, id: id, baseURL: binding.uploader.localBaseURL}
	defer writer.end()
	uploader := binding.originalUploader()
	uploader.storage = writer
	out, err := uploader.Rewrite(ctx, id, result)
	if err != nil {
		if errors.Is(err, errLocalImageUnavailable) {
			return fail("image_result_unavailable", "Generated images could not be saved: "+err.Error()+".")
		}
		reason := safeImageOriginalError(err)
		return fail("result_unknown", "The original response did not yield all usable images: "+reason+"; do not resubmit the generation.")
	}
	if len(writer.refs) == 0 {
		return fail("result_unknown", "The original response did not yield all usable images; do not resubmit the generation.")
	}
	if ctx.Err() != nil {
		ReportImageTaskFailure(ctx, id, http.StatusGatewayTimeout, imageTaskErrorJSON("result_unknown", "The original image delivery timed out."), "delivery")
		return ErrImageTaskUnavailable.WithCause(ctx.Err())
	}
	at := time.Now().UTC().Truncate(time.Second)
	if err := writer.complete(at); err != nil {
		return fail("image_result_unavailable", "Generated images could not be finalized in local storage.")
	}
	return s.finishRecord(ctx, task, ImageTaskStatusCompleted, statusCode, out, nil, at, writer.refs, binding.uploader.localDirectoryID, true)
}

// OpenLocalResult uses the original task record as the sole authorization and
// metadata lookup. It never starts generation or reads upstream storage.
func (s *ImageTaskService) OpenLocalResult(ctx context.Context, id, indexText, token string) (*LocalImageDownload, error) {
	if !localImageTaskID.MatchString(id) || len(token) != 43 {
		return nil, ErrImageTaskNotFound
	}
	index, err := strconv.Atoi(indexText)
	if err != nil || index < 0 || strconv.Itoa(index) != indexText {
		return nil, ErrImageTaskNotFound
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(decoded) != 32 {
		return nil, ErrImageTaskNotFound
	}
	if s == nil || s.store == nil {
		return nil, ErrImageResultUnavailable
	}
	task, err := s.store.Get(ctx, id)
	if errors.Is(err, ErrImageTaskNotFound) {
		return nil, ErrImageTaskNotFound
	}
	if err != nil {
		return nil, ErrImageResultUnavailable
	}
	if task.ID != id || task.StorageKind != "local" || task.Status != ImageTaskStatusCompleted || index >= len(task.LocalResults) {
		return nil, ErrImageTaskNotFound
	}
	ref := task.LocalResults[index]
	hash := sha256.Sum256(decoded)
	if subtle.ConstantTimeCompare(ref.TokenHash[:], hash[:]) != 1 {
		return nil, ErrImageTaskNotFound
	}
	if time.Now().Unix() >= task.ResultExpiresAt {
		return nil, ErrImageResultExpired
	}
	directory := s.localStore
	if s.lookupLocalStore != nil {
		directory = s.lookupLocalStore(task.LocalDirectoryID)
	}
	download, err := directory.openResult(id, index, ref, task.ResultExpiresAt)
	if err != nil {
		if time.Now().Unix() >= task.ResultExpiresAt {
			return nil, ErrImageResultExpired
		}
		return nil, ErrImageResultUnavailable
	}
	if download.Expired() {
		_ = download.Reader.Close()
		return nil, ErrImageResultExpired
	}
	return download, nil
}
