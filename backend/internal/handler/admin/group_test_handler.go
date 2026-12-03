package admin

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// GroupTestModel is a public group model, not an account mapping target.
type GroupTestModel struct {
	ID       string `json:"id"`
	Testable bool   `json:"testable"`
	Reason   string `json:"reason,omitempty"`
}

type GroupTestCatalogue struct {
	Protocol string           `json:"protocol"`
	Models   []GroupTestModel `json:"models"`
}

// GroupTestDirectory is injected at route registration, avoiding the
// dependency from admin back to the gateway handler package.
type GroupTestDirectory func(context.Context, *service.Group, string) (GroupTestCatalogue, error)

func (h *GroupHandler) groupTestTarget(c *gin.Context) (*service.Group, bool) {
	subject, subjectOK := middleware.GetAuthSubjectFromContext(c)
	role, roleOK := middleware.GetUserRoleFromContext(c)
	if c.GetString("auth_method") != service.AuditAuthMethodJWT || !subjectOK || subject.UserID <= 0 || !roleOK || role != service.RoleAdmin {
		response.Forbidden(c, "Administrator login is required for group testing")
		return nil, false
	}
	if h.rejectUnsupportedSimpleModeOperation(c, "advanced") {
		return nil, false
	}
	groupID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || groupID <= 0 {
		response.BadRequest(c, "Invalid group ID")
		return nil, false
	}
	group, err := h.adminService.GetGroupForTest(c.Request.Context(), groupID)
	if err != nil {
		response.ErrorFrom(c, err)
		return nil, false
	}
	if group == nil || !group.IsActive() {
		response.BadRequest(c, "Group is disabled; no request was made")
		return nil, false
	}
	return group, true
}

// GroupTestModels returns only the existing client directory's public IDs.
func (h *GroupHandler) GroupTestModels(directory GroupTestDirectory) gin.HandlerFunc {
	return func(c *gin.Context) {
		group, ok := h.groupTestTarget(c)
		if !ok {
			return
		}
		if directory == nil {
			response.Error(c, http.StatusServiceUnavailable, "Group model directory is unavailable; please retry")
			return
		}
		protocol := strings.TrimSpace(c.Query("protocol"))
		models, err := directory(c.Request.Context(), group, protocol)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		response.Success(c, models)
	}
}

type GroupTestComplete struct {
	Status        string `json:"status"`
	ElapsedMS     int64  `json:"elapsed_ms"`
	AccountID     int64  `json:"account_id,omitempty"`
	AccountName   string `json:"account_name,omitempty"`
	UpstreamModel string `json:"upstream_model,omitempty"`
	Error         string `json:"error,omitempty"`
}

type GroupTestExecutor func(context.Context, *service.Group, int64, string, string, func(service.GroupProbeAttempt)) GroupTestComplete

// GroupTest accepts only a concrete public model and a closed protocol enum.
// Its executor constructs the actual probe on the server.
func (h *GroupHandler) GroupTest(execute GroupTestExecutor) gin.HandlerFunc {
	return func(c *gin.Context) {
		group, ok := h.groupTestTarget(c)
		if !ok {
			return
		}
		if execute == nil {
			response.Error(c, http.StatusServiceUnavailable, "Group test unavailable")
			return
		}
		var input struct {
			Model    string `json:"model"`
			Protocol string `json:"protocol"`
		}
		decoder := json.NewDecoder(io.LimitReader(c.Request.Body, 4097))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil || input.Model == "" || len(input.Model) > 512 {
			response.BadRequest(c, "A concrete public model and test interface are required")
			return
		}
		var extra any
		if err := decoder.Decode(&extra); err != io.EOF {
			response.BadRequest(c, "Invalid group test request")
			return
		}
		subject, _ := middleware.GetAuthSubjectFromContext(c)
		c.Header("Content-Type", "text/event-stream")
		c.Header("Cache-Control", "no-store")
		c.Header("X-Accel-Buffering", "no")
		c.Status(http.StatusOK)
		var mu sync.Mutex
		emit := func(event any) {
			mu.Lock()
			defer mu.Unlock()
			if c.Request.Context().Err() != nil {
				return
			}
			raw, err := json.Marshal(event)
			if err != nil {
				return
			}
			_, _ = c.Writer.Write([]byte("data: " + string(raw) + "\n\n"))
			c.Writer.Flush()
		}
		emit(gin.H{"type": "start", "model": input.Model, "protocol": input.Protocol})
		result := execute(c.Request.Context(), group, subject.UserID, input.Model, input.Protocol, func(attempt service.GroupProbeAttempt) {
			emit(gin.H{"type": "attempt", "attempt": attempt})
		})
		emit(gin.H{"type": "complete", "complete": result})
	}
}
