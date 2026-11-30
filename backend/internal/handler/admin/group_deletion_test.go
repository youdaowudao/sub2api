package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type groupDeletionAdminStub struct {
	stubAdminService
	options []service.GroupDeleteOptions
}

func (s *groupDeletionAdminStub) GetGroupDeletionPreview(context.Context, int64) (*service.GroupDeletionPreview, error) {
	return &service.GroupDeletionPreview{BoundKeyCount: 3, MigrationSupported: true, Targets: []service.GroupOption{{ID: 2, Name: "target", Platform: service.PlatformAnthropic}}}, nil
}
func (s *groupDeletionAdminStub) DeleteGroupWithOptions(_ context.Context, _ int64, o service.GroupDeleteOptions) (int64, error) {
	s.options = append(s.options, o)
	if o.Mode == service.GroupDeleteEmpty {
		return 0, service.ErrGroupHasBoundKeys
	}
	return 3, nil
}

func TestGroupDeletionHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, simple := range []bool{false, true} {
		cfg := &config.Config{}
		if simple {
			cfg.RunMode = config.RunModeSimple
		}
		svc := &groupDeletionAdminStub{}
		h := NewGroupHandlerWithConfig(svc, nil, nil, cfg)
		r := gin.New()
		r.GET("/groups/:id/deletion-preview", h.GetDeletionPreview)
		r.DELETE("/groups/:id", h.Delete)
		preview := httptest.NewRecorder()
		r.ServeHTTP(preview, httptest.NewRequest(http.MethodGet, "/groups/1/deletion-preview", nil))
		require.Equal(t, 200, preview.Code)
		require.Contains(t, preview.Body.String(), `"bound_key_count":3`)
		require.NotContains(t, preview.Body.String(), `"key":`)
		for _, query := range []string{"?mode=", "?mode=migrate", "?mode=migrate&target_group_id=0", "?mode=without_migration&target_group_id=0", "?target_group_id=2", "?mode=migrate&mode=empty&target_group_id=2", "?mode=wat", "?mode=migrate&target_group_id=2&target_group_id=3"} {
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/groups/1"+query, nil))
			require.Equal(t, 400, w.Code, query)
			require.Contains(t, w.Body.String(), "INVALID_GROUP_DELETE_OPTIONS")
		}
		require.Empty(t, svc.options)
		require.Empty(t, svc.deletedGroupIDs)
		require.Empty(t, svc.guardedDeletedGroupIDs)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/groups/1?mode=empty", nil))
		require.Equal(t, 409, w.Code)
		require.Contains(t, w.Body.String(), "GROUP_HAS_BOUND_KEYS")
		w = httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/groups/1?mode=migrate&target_group_id=2", nil))
		require.Equal(t, 200, w.Code)
		require.Contains(t, w.Body.String(), `"migrated_keys":3`)
		require.Equal(t, service.GroupDeleteOptions{Mode: service.GroupDeleteMigrate, TargetGroupID: 2}, svc.options[1])
		w = httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/groups/1?mode=without_migration", nil))
		require.Equal(t, 200, w.Code)
		require.Equal(t, service.GroupDeleteWithoutMigration, svc.options[2].Mode)
		w = httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/groups/1", nil))
		require.Equal(t, 200, w.Code)
		require.NotContains(t, w.Body.String(), "migrated_keys")
		if simple {
			require.Equal(t, []int64{1}, svc.guardedDeletedGroupIDs)
		} else {
			require.Equal(t, []int64{1}, svc.deletedGroupIDs)
		}
	}
}
