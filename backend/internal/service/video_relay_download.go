package service

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

var (
	videoRangePattern            = regexp.MustCompile(`^bytes=([0-9]*)-([0-9]*)$`)
	videoContentRangePattern     = regexp.MustCompile(`^bytes ([0-9]+)-([0-9]+)/([0-9]+)$`)
	videoUnsatisfiedRangePattern = regexp.MustCompile(`^bytes \*/([0-9]+)$`)
)

type videoRelayRange struct {
	start int64
	end   int64
}

func parseVideoRelayRange(header string) (*videoRelayRange, error) {
	if header == "" {
		return nil, nil
	}
	parts := videoRangePattern.FindStringSubmatch(strings.TrimSpace(header))
	if len(parts) == 0 || parts[1] == "" && parts[2] == "" {
		return nil, errors.New("invalid video byte range")
	}
	var err error
	span := &videoRelayRange{start: -1, end: -1}
	if parts[1] != "" {
		span.start, err = strconv.ParseInt(parts[1], 10, 64)
		if err != nil {
			return nil, err
		}
	}
	if parts[2] != "" {
		span.end, err = strconv.ParseInt(parts[2], 10, 64)
		if err != nil {
			return nil, err
		}
	}
	if span.start < 0 && span.end == 0 || span.start >= 0 && span.end >= 0 && span.end < span.start {
		return nil, errors.New("invalid video byte limits")
	}
	return span, nil
}

func (span *videoRelayRange) forLength(total int64) (int64, int64, bool) {
	if span == nil || total <= 0 || span.start >= total {
		return 0, 0, false
	}
	if span.start < 0 {
		first := total - span.end
		if first < 0 {
			first = 0
		}
		return first, total - 1, true
	}
	end := total - 1
	if span.end >= 0 {
		end = min(end, span.end)
	}
	return span.start, end, true
}

type VideoRelayDownload struct {
	TaskID       string
	Status       int
	Length       int64
	ContentRange string
	Reader       io.Reader
	Close        func()
	Deadline     time.Time
}

func validateVideoRelayMedia(resp *http.Response, wanted *videoRelayRange) (*VideoRelayDownload, error) {
	invalid := errors.New("upstream response does not contain the requested MP4 data")
	types := resp.Header.Values("Content-Type")
	if resp.Uncompressed {
		return nil, invalid
	}
	for _, raw := range resp.Header.Values("Content-Encoding") {
		if encoding := strings.ToLower(strings.TrimSpace(raw)); encoding != "" && encoding != "identity" {
			return nil, invalid
		}
	}
	declaredMP4 := false
	if len(types) == 1 {
		mediaType, _, err := mime.ParseMediaType(types[0])
		declaredMP4 = err == nil && mediaType == "video/mp4"
	}
	download := &VideoRelayDownload{Status: resp.StatusCode, Length: resp.ContentLength, Reader: resp.Body}
	ranges := resp.Header.Values("Content-Range")
	checkSignature := true
	switch resp.StatusCode {
	case http.StatusOK:
		if len(ranges) != 0 {
			return nil, invalid
		}
	case http.StatusPartialContent:
		if len(ranges) != 1 {
			return nil, invalid
		}
		fields := videoContentRangePattern.FindStringSubmatch(ranges[0])
		if len(fields) == 0 {
			return nil, invalid
		}
		start, a := strconv.ParseInt(fields[1], 10, 64)
		end, b := strconv.ParseInt(fields[2], 10, 64)
		total, c := strconv.ParseInt(fields[3], 10, 64)
		if a != nil || b != nil || c != nil || start > end || end >= total {
			return nil, invalid
		}
		first, last, ok := wanted.forLength(total)
		if !ok || first != start || last != end {
			return nil, invalid
		}
		length := end - start + 1
		if resp.ContentLength >= 0 && resp.ContentLength != length {
			return nil, invalid
		}
		download.Length = length
		download.ContentRange = fmt.Sprintf("bytes %d-%d/%d", start, end, total)
		checkSignature = start == 0 && length >= 12
	default:
		return nil, invalid
	}
	if checkSignature {
		reader := bufio.NewReader(resp.Body)
		download.Reader = reader
		if !checkVideoRelayMP4(reader, download.Status, download.Length, declaredMP4) {
			return download, invalid
		}
	} else if !declaredMP4 {
		return nil, invalid
	}
	return download, nil
}

func videoRelayRangeError() *VideoRelayError {
	return &VideoRelayError{Status: http.StatusRequestedRangeNotSatisfiable, Code: "invalid_request_error", Message: "Request a single valid byte range for this video. 下载范围无效，请只请求一段有效范围。"}
}

func (s *VideoRelayService) Download(c *gin.Context, key *APIKey, id string, ranges []string) (*VideoRelayDownload, *VideoRelayError) {
	ctx := c.Request.Context()
	started := time.Now()
	task, err := s.GetOwned(ctx, key, id)
	if err != nil {
		return nil, err
	}
	return s.downloadOwned(ctx, c, task, ranges, false, task.downloadDeadline(started))
}

// DownloadByUser is the logged-in owner's download, independent of whether
// their original customer key still exists. Only the verified task supplies
// the original request scope for the existing upstream header variables.
func (s *VideoRelayService) DownloadByUser(c *gin.Context, userID int64, id string, ranges []string) (*VideoRelayDownload, *VideoRelayError) {
	ctx := c.Request.Context()
	started := time.Now()
	task, err := s.GetOwnedByUser(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	ctx = WithHeaderOverrideRequestScope(ctx, task.UserID, task.APIKeyID, &task.GroupID)
	// Keep the actual request context (including JWT/session identity) and
	// attach only the original task's header-variable scope. Ops reporting
	// reads the same scope from c.Request.Context().
	c.Request = c.Request.WithContext(ctx)
	return s.downloadOwned(ctx, c, task, ranges, true, task.downloadDeadline(started))
}

func (s *VideoRelayService) downloadOwned(ctx context.Context, c *gin.Context, task *VideoRelayTask, ranges []string, web bool, deadline time.Time) (*VideoRelayDownload, *VideoRelayError) {
	if !task.CanDownload() {
		return nil, &VideoRelayError{Status: http.StatusConflict, Code: "invalid_request_error", Message: "The video is not available for download. Check the task status first. 视频还不能下载，请先查询任务状态。"}
	}
	if videoDeadlinePassed(deadline) {
		return nil, VideoRelayRetentionError()
	}
	var rangeHeader string
	if len(ranges) > 1 || len(ranges) == 1 && strings.TrimSpace(ranges[0]) == "" {
		return nil, videoRelayRangeError()
	}
	if len(ranges) == 1 {
		rangeHeader = strings.TrimSpace(ranges[0])
	}
	wanted, rangeErr := parseVideoRelayRange(rangeHeader)
	if rangeErr != nil {
		return nil, videoRelayRangeError()
	}
	if download, failure := s.downloadStored(ctx, task, wanted, deadline); download != nil || failure != nil {
		return download, failure
	}
	if videoDeadlinePassed(deadline) {
		return nil, VideoRelayRetentionError()
	}
	unavailable := &VideoRelayError{Status: http.StatusBadGateway, Code: "upstream_error", Message: videoRelayDownloadMessage}
	if ctx.Err() != nil {
		return nil, unavailable
	}
	route, release := s.originalRoute(ctx, task)
	if videoDeadlinePassed(deadline) {
		releaseVideoRelaySlot(release)
		return nil, VideoRelayRetentionError()
	}
	if route == nil {
		return nil, unavailable
	}
	req, buildErr := buildVideoRelayMediaRequest(ctx, route, task, rangeHeader)
	if buildErr != nil {
		releaseVideoRelaySlot(release)
		return nil, unavailable
	}
	if videoDeadlinePassed(deadline) {
		releaseVideoRelaySlot(release)
		return nil, VideoRelayRetentionError()
	}
	resp, roundTripErr := s.gateway.httpUpstream.Do(req, route.proxyURL, route.account.ID, route.account.Concurrency)
	if roundTripErr != nil {
		releaseVideoRelaySlot(release)
		if videoDeadlinePassed(deadline) {
			return nil, VideoRelayRetentionError()
		}
		_ = s.gateway.handleOpenAIUpstreamTransportError(ctx, c, route.account, roundTripErr, false)
		if !web {
			unavailable.UpstreamStatus = http.StatusBadGateway
		}
		return nil, unavailable
	}
	var once sync.Once
	closeBody := func() {
		once.Do(func() {
			_ = resp.Body.Close()
			releaseVideoRelaySlot(release)
		})
	}
	stop := context.AfterFunc(ctx, closeBody)
	closeDownload := func() {
		stop()
		closeBody()
	}
	reader := io.Reader(resp.Body)
	kind := "http_error"
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusPartialContent {
		download, err := validateVideoRelayMedia(resp, wanted)
		if err == nil {
			if videoDeadlinePassed(deadline) {
				closeDownload()
				return nil, VideoRelayRetentionError()
			}
			download.TaskID, download.Close, download.Deadline = task.TaskID, closeDownload, deadline
			return download, nil
		}
		kind = "invalid_response"
		if download != nil {
			reader = download.Reader
		}
	}
	// Preserve the full bounded error for account state and Ops, including
	// structured errors that need to be parsed as complete JSON.
	limit := int64(maxBodyMatchLen)
	if kind == "http_error" {
		limit = videoRelayResponseLimit + 1
	}
	readCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	stopRead := context.AfterFunc(readCtx, closeBody)
	body, readErr := io.ReadAll(io.LimitReader(reader, limit))
	stopRead()
	cancel()
	closeDownload()
	if videoDeadlinePassed(deadline) {
		return nil, VideoRelayRetentionError()
	}
	accountBody := body
	if kind == "http_error" && (readErr != nil || len(body) > videoRelayResponseLimit) {
		accountBody = nil
	}
	s.recordUpstreamError(ctx, c, route, resp, accountBody, task.UpstreamModel, kind)
	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && wanted != nil {
		if ranges := resp.Header.Values("Content-Range"); len(ranges) == 1 {
			if fields := videoUnsatisfiedRangePattern.FindStringSubmatch(ranges[0]); len(fields) != 0 {
				if total, err := strconv.ParseInt(fields[1], 10, 64); err == nil {
					if _, _, satisfiable := wanted.forLength(total); !satisfiable {
						failure := videoRelayRangeError()
						failure.ContentRange = "bytes */" + strconv.FormatInt(total, 10)
						return nil, failure
					}
				}
			}
		}
	}
	// Rules can use the prefix from this same read, even if the body was
	// truncated or larger than the limit for account-state handling.
	if web {
		return nil, unavailable
	}
	ruleBody := body[:min(len(body), maxBodyMatchLen)]
	return nil, videoRelayUpstreamError(c, route.account, resp.StatusCode, ruleBody, videoRelayDownloadMessage)
}

// Both the customer download and background copy use the same original media
// request construction and header overrides.
func buildVideoRelayMediaRequest(ctx context.Context, route *videoRelayRoute, task *VideoRelayTask, byteRange string) (*http.Request, error) {
	req, err := route.taskRequest(ctx, task.UpstreamTaskID, true)
	if err != nil {
		return nil, err
	}
	deleteHeaderAllForms(req.Header, "range")
	if byteRange != "" {
		req.Header.Set("Range", byteRange)
	}
	req.Header.Set("Accept", "video/mp4")
	req.Header.Set("Accept-Encoding", "identity")
	return req, nil
}
