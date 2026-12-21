package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const (
	geminiTaskMaxOriginalBytes = 200 << 20
	ImageSVGContentType        = "image/svg+xml"
)

// GeminiImageTaskResponse belongs to one background task. ForwardNative fills it
// before the async image service persists the originals.
type GeminiImageTaskResponse struct {
	SVG          bool
	Dispatched   bool
	Unsent       bool
	ForwardError error
	readLimit    int64
	originalMax  int64
	status       int
	body         gjson.Result
}

type geminiImageTaskResponseKey struct{}

func WithGeminiImageTaskResponse(ctx context.Context, task *GeminiImageTaskResponse) context.Context {
	return context.WithValue(ctx, geminiImageTaskResponseKey{}, task)
}

func geminiImageTaskResponseFromContext(ctx context.Context) *GeminiImageTaskResponse {
	if ctx == nil {
		return nil
	}
	task, _ := ctx.Value(geminiImageTaskResponseKey{}).(*GeminiImageTaskResponse)
	return task
}

// MarkGeminiImageTaskUnsent records only a locally proven failure in the HTTP
// client. The caller still treats entering Do as the end of the retry budget.
func MarkGeminiImageTaskUnsent(ctx context.Context) {
	if task := geminiImageTaskResponseFromContext(ctx); task != nil {
		task.Unsent = true
	}
}

func ValidateGeminiImageTaskRequest(body []byte) (svg bool, err error) {
	body = bytes.TrimSpace(body)
	if len(body) == 0 || body[0] != '{' || !gjson.ValidBytes(body) {
		return false, errors.New("request body must be a valid JSON object for a Gemini image task")
	}
	if gjson.GetBytes(body, "stream").Bool() {
		return false, errors.New("streaming cannot be submitted as a Gemini image task")
	}
	if !geminiRequestAsksForImageOutput(body) {
		return false, errors.New("generationConfig.responseModalities must include IMAGE")
	}
	for _, config := range []string{"generationConfig", "generation_config"} {
		for _, image := range []string{"imageConfig", "image_config"} {
			if gjson.GetBytes(body, config+"."+image+".task").String() == "SVG_LAYERING" {
				return true, nil
			}
		}
	}
	return false, nil
}

func geminiNativeUsesCodeAssistStream(account *Account, action string, stream bool) bool {
	return account.Type == AccountTypeOAuth && !stream && action == "generateContent" &&
		strings.TrimSpace(account.GetCredential("project_id")) != ""
}

func GeminiImageTaskAccountEligible(account *Account) bool {
	if account == nil || account.Platform != PlatformGemini {
		return false
	}
	switch account.Type {
	case AccountTypeAPIKey, AccountTypeServiceAccount:
		return true
	case AccountTypeOAuth:
		return !geminiNativeUsesCodeAssistStream(account, "generateContent", false)
	default:
		return false
	}
}

func (a *GeminiImageTaskResponse) reserve(ctx context.Context, limit int64) error {
	// Compute the generous decoded bound without overflowing 3*limit.
	originalMax := min(int64(geminiTaskMaxOriginalBytes), limit/4*3+limit%4*3/4)
	processing := originalMax
	if a.SVG {
		processing += originalMax
	}
	overlap := max(limit, processing)
	if limit <= 0 || limit > math.MaxInt64-1-overlap || int64(int(limit+1)) != limit+1 {
		return pkghttputil.ErrRequestBodyMemoryBudget
	}
	if err := pkghttputil.ReserveRequestBodyMemory(ctx, limit+1+overlap); err != nil {
		return err
	}
	a.readLimit, a.originalMax = limit, originalMax
	return nil
}

func (a *GeminiImageTaskResponse) HasResponse() bool { return a.body.IsObject() }

func (a *GeminiImageTaskResponse) read(c *gin.Context, resp *http.Response, account *Account, requestID string, s *GeminiMessagesCompatService) (*ClaudeUsage, error) {
	buf := make([]byte, int(a.readLimit)+1)
	n := 0
	for n < len(buf) {
		read, err := resp.Body.Read(buf[n:])
		n += read
		if n == len(buf) {
			return nil, fmt.Errorf("%w: limit=%d", ErrUpstreamResponseBodyTooLarge, a.readLimit)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	payload := string(buf[:n])
	if !gjson.Valid(payload) {
		return nil, errors.New("upstream Gemini returned an incomplete or invalid JSON response")
	}
	root := gjson.Parse(payload)
	if !root.IsObject() {
		return nil, errors.New("upstream Gemini returned an invalid image response object")
	}
	if account.Type == AccountTypeOAuth {
		if inner := root.Get("response"); inner.IsObject() {
			root = inner
		}
	}
	a.status, a.body = resp.StatusCode, root
	observer := upstreamResponseModelObserverFromContext(c)
	for _, path := range []string{"modelVersion", "response.modelVersion", "response.response.modelVersion"} {
		if model := root.Get(path); model.Type == gjson.String && strings.TrimSpace(model.Str) != "" {
			observer.Observe(strings.Clone(truncateString(strings.TrimSpace(model.Str), 4*upstreamResponseModelMaxLength)), true)
			break
		}
	}
	if counter := geminiImageOutputCounterFromContext(c); counter != nil {
		counter.count = countGeminiImageParts(root.Get("candidates"))
	}
	if sig, ok := detectGeminiResponseObjectSignal(root); ok {
		sig.Message = RedactGeminiImageTaskError(sig.Message)
		sig.Detail = ""
		s.markGeminiResponseSignal(c, account, sig, false, requestID)
	} else if isGeminiEmptyResponseObject(root) {
		s.markGeminiEmptyResponse(c, account, false, requestID)
	}
	return extractGeminiUsageResult(geminiUsageField(root, "usageMetadata", "usage_metadata")), nil
}
