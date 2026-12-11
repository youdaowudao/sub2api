package handler

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestOpsAdminDiagnosticPreservesTerminalResponseAndQueue(t *testing.T) {
	setupOpsErrorLogTestQueue(t, 4)
	t.Cleanup(func() { resetOpsErrorLoggerStateForTest(t); opsErrorLogQueueBytes.Store(0) })
	opsErrorLogQueueBytes.Store(0)
	ops := service.NewOpsService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	r := gin.New()
	r.Use(OpsErrorLoggerMiddleware(ops))
	r.POST("/v1/responses", func(c *gin.Context) {
		if c.Query("diagnostic") == "yes" {
			setOpsAdminForwardDiagnostic(c, errors.New("stream usage incomplete: missing terminal event"), true)
		}
		c.JSON(http.StatusBadGateway, gin.H{"error": gin.H{"type": "upstream_error", "message": opsAdminForwardMessage}})
	})
	run := func(query string) (string, *service.OpsInsertErrorLogInput) {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/responses"+query, nil))
		require.Equal(t, http.StatusBadGateway, w.Code)
		job := <-opsErrorLogQueue
		opsErrorLogQueueLen.Add(-1)
		opsErrorLogQueueBytes.Add(-job.queuedBytes)
		return w.Body.String(), job.entry
	}
	oldBody, old := run("")
	body, diagnostic := run("?diagnostic=yes")
	require.Equal(t, oldBody, body)
	require.Equal(t, old.ErrorMessage, diagnostic.ErrorMessage)
	require.Equal(t, old.ErrorBody, diagnostic.ErrorBody)
	require.Equal(t, old.StatusCode, diagnostic.StatusCode)
	require.Equal(t, old.ErrorPhase, diagnostic.ErrorPhase)
	require.Equal(t, old.ErrorOwner, diagnostic.ErrorOwner)
	require.Equal(t, old.ErrorSource, diagnostic.ErrorSource)
	require.NotNil(t, service.DecodeOpsAdminDiagnostic(diagnostic.AdminDiagnostic))
	require.Equal(t, "stream_missing_terminal", service.DecodeOpsAdminDiagnostic(diagnostic.AdminDiagnostic).Kind)
	require.Equal(t, estimateOpsErrorLogJobBytes(old), estimateOpsErrorLogJobBytes(diagnostic))
}

func TestOpsAdminDiagnosticDoesNotChangeQueueAdmission(t *testing.T) {
	setupOpsErrorLogTestQueue(t, 1)
	t.Cleanup(func() { resetOpsErrorLoggerStateForTest(t); opsErrorLogQueueBytes.Store(0) })
	ops := service.NewOpsService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	base := service.OpsInsertErrorLogInput{ErrorPhase: "upstream", ErrorType: "upstream_error"}
	diagnostic := base
	diagnostic.AdminDiagnostic = service.OpsAdminForwardDiagnostic(errors.New("stream usage incomplete: missing terminal event"))
	cost := estimateOpsErrorLogJobBytes(&base)
	require.Equal(t, cost, estimateOpsErrorLogJobBytes(&diagnostic))
	for _, input := range []*service.OpsInsertErrorLogInput{&base, &diagnostic} {
		opsErrorLogQueueBytes.Store(opsErrorLogMaxQueueBytes - cost)
		enqueueOpsErrorLog(ops, input)
		require.Len(t, opsErrorLogQueue, 1)
		enqueueOpsErrorLog(ops, &base)
		require.Len(t, opsErrorLogQueue, 1)
		job := <-opsErrorLogQueue
		opsErrorLogQueueLen.Add(-1)
		opsErrorLogQueueBytes.Add(-job.queuedBytes)
		require.Equal(t, opsErrorLogMaxQueueBytes-cost, opsErrorLogQueueBytes.Load())
	}
	opsErrorLogQueueBytes.Store(0)
	enqueueOpsErrorLog(ops, &diagnostic)
	require.Len(t, opsErrorLogQueue, 1)
	require.Equal(t, cost, opsErrorLogQueueBytes.Load())
	// Enough byte budget remains; this enqueue must be rejected by the full channel.
	enqueueOpsErrorLog(ops, &base)
	require.Len(t, opsErrorLogQueue, 1)
	require.Equal(t, cost, opsErrorLogQueueBytes.Load())
	fullJob := <-opsErrorLogQueue
	opsErrorLogQueueLen.Add(-1)
	opsErrorLogQueueBytes.Add(-fullJob.queuedBytes)
	require.Zero(t, OpsErrorLogQueueBytes())
	oversize := base
	oversize.AdminDiagnostic = strings.Repeat("x", 257)
	enqueueOpsErrorLog(ops, &oversize)
	job := <-opsErrorLogQueue
	require.Empty(t, job.entry.AdminDiagnostic)
	require.Equal(t, base.ErrorType, job.entry.ErrorType)
	opsErrorLogQueueLen.Add(-1)
	opsErrorLogQueueBytes.Add(-job.queuedBytes)
	require.Zero(t, OpsErrorLogQueueBytes())
}

func TestOpsAdminDiagnosticExcludesWire200AndOtherFinalRows(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	setOpsAdminForwardDiagnostic(c, errors.New("stream usage incomplete: missing terminal event"), true)
	for _, status := range []int{200, 499, 503} {
		entry := &service.OpsInsertErrorLogInput{StatusCode: status, ErrorPhase: "upstream", ErrorOwner: "provider", ErrorMessage: opsAdminForwardMessage}
		applyOpsAdminDiagnostic(c, entry)
		require.Empty(t, entry.AdminDiagnostic)
	}
	entry := &service.OpsInsertErrorLogInput{StatusCode: 502, ErrorPhase: "upstream", ErrorOwner: "provider", ErrorMessage: opsAdminForwardMessage}
	applyOpsAdminDiagnostic(c, entry)
	require.NotEmpty(t, entry.AdminDiagnostic)
	ws := int16(service.RequestTypeWSV2)
	entry.RequestType = &ws
	entry.AdminDiagnostic = ""
	applyOpsAdminDiagnostic(c, entry)
	require.Empty(t, entry.AdminDiagnostic)
}

func TestOpsAdminDiagnosticParsedSSEAndOrdinaryMarkKeepOriginalStatus(t *testing.T) {
	setupOpsErrorLogTestQueue(t, 4)
	t.Cleanup(func() { resetOpsErrorLoggerStateForTest(t); opsErrorLogQueueBytes.Store(0) })
	opsErrorLogQueueBytes.Store(0)
	ops := service.NewOpsService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	router := gin.New()
	router.Use(OpsErrorLoggerMiddleware(ops))
	router.POST("/v1/responses", func(c *gin.Context) {
		c.Header("Content-Type", "text/event-stream")
		c.Status(http.StatusOK)
		c.Writer.Flush()
		setOpsAdminForwardDiagnostic(c, errors.New("stream usage incomplete: missing terminal event"), true)
		service.MarkOpsStreamError(c, "upstream_error", opsAdminForwardMessage, http.StatusBadGateway)
		if c.Query("parsed") == "yes" {
			_, _ = c.Writer.WriteString("data: {\"type\":\"error\",\"error\":{\"type\":\"upstream_error\",\"message\":\"Upstream request failed\"}}\n\n")
		}
	})
	for _, tc := range []struct {
		query          string
		status         int
		wantDiagnostic bool
	}{
		{"?parsed=yes", 502, true},
		{"", 200, false},
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/responses"+tc.query, nil))
		require.Equal(t, http.StatusOK, w.Code)
		require.Len(t, opsErrorLogQueue, 1)
		job := <-opsErrorLogQueue
		opsErrorLogQueueLen.Add(-1)
		opsErrorLogQueueBytes.Add(-job.queuedBytes)
		require.Equal(t, tc.status, job.entry.StatusCode)
		require.Equal(t, tc.wantDiagnostic, job.entry.AdminDiagnostic != "")
	}
}

func TestOpsAdminRoutingDiagnosticAttachesOnlyToOldRoutingFailure(t *testing.T) {
	setupOpsErrorLogTestQueue(t, 4)
	t.Cleanup(func() { resetOpsErrorLoggerStateForTest(t); opsErrorLogQueueBytes.Store(0) })
	opsErrorLogQueueBytes.Store(0)
	ops := service.NewOpsService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	r := gin.New()
	r.Use(OpsErrorLoggerMiddleware(ops))
	r.POST("/v1/responses", func(c *gin.Context) {
		c.Set(opsAdminDiagnosticKey, `{"kind":"routing_selection","pool":0}`)
		markOpsRoutingCapacityLimited(c)
		if c.Query("result") == "recovered" {
			c.Set(service.OpsUpstreamErrorsKey, []*service.OpsUpstreamErrorEvent{{UpstreamStatusCode: 429, Message: "prior attempt failed"}})
			c.JSON(http.StatusOK, gin.H{"status": "completed"})
			return
		}
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": gin.H{"type": "api_error", "message": opsAdminRoutingMessage}})
	})
	for _, tc := range []struct {
		query      string
		diagnostic bool
	}{{"", true}, {"?result=recovered", false}} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/responses"+tc.query, nil))
		require.Len(t, opsErrorLogQueue, 1)
		job := <-opsErrorLogQueue
		opsErrorLogQueueLen.Add(-1)
		opsErrorLogQueueBytes.Add(-job.queuedBytes)
		require.Equal(t, tc.diagnostic, job.entry.AdminDiagnostic != "")
		if tc.diagnostic {
			require.Equal(t, "routing", job.entry.ErrorPhase)
			require.Equal(t, 503, job.entry.StatusCode)
		}
	}
}
