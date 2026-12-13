//go:build unit && !red_old

package admin

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type key403Repo struct {
	service.SettingRepository
	writes int
}

func (r *key403Repo) CompareAndSetKey403Policy(_ context.Context, base int64, mode string) (service.Key403Policy, error) {
	r.writes++
	if base == 1 {
		return service.Key403Policy{}, service.ErrKey403Conflict
	}
	if base == 2 {
		return service.Key403Policy{}, errors.New("test store unavailable")
	}
	return service.Key403Policy{Revision: base + 1, Mode: mode}, nil
}

func TestUpdateKey403Policy(t *testing.T) {
	repo := &key403Repo{}
	h := &SettingHandler{settingService: service.NewSettingService(repo, nil)}
	put := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings/openai-403-policy", strings.NewReader(body))
		h.UpdateKey403Policy(c)
		return rec
	}
	for _, invalid := range []string{
		`{}`, `{"mode":"temp_only"}`, `{"mode":"temp_only","base_revision":null}`,
		`{"mode":"temp_only","base_revision":-1}`, `{"mode":"temp_only","base_revision":1.5}`,
		`{"mode":"temp_only","base_revision":9007199254740991}`, `{"mode":"other","base_revision":0}`,
		`{"mode":"escalate","base_revision":0,"threshold":1}`, `{"mode":"temp_only","base_revision":0} {}`,
	} {
		require.Equal(t, 400, put(invalid).Code, invalid)
	}
	require.Zero(t, repo.writes)
	rec := put(`{"mode":"temp_only","base_revision":0}`)
	require.Equal(t, 200, rec.Code)
	require.Contains(t, rec.Body.String(), `"revision":1`)
	require.Contains(t, rec.Body.String(), `"threshold":3`)
	require.Equal(t, 409, put(`{"mode":"escalate","base_revision":1}`).Code)
	require.Equal(t, 500, put(`{"mode":"escalate","base_revision":2}`).Code)
	require.Equal(t, 3, repo.writes)
}
