//go:build unit && !red_old

package admin

import (
	"context"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type videoWarningSettingRepo struct{ *settingHandlerRepoStub }

func (r *videoWarningSettingRepo) Set(_ context.Context, key, value string) error {
	r.values[key] = value
	return nil
}

func TestUpdateVideoPriceWarning(t *testing.T) {
	repo := &videoWarningSettingRepo{&settingHandlerRepoStub{values: map[string]string{}}}
	h := NewSettingHandler(service.NewSettingService(repo, &config.Config{}), nil, nil, nil, nil, nil, nil)
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`{"margin_percent":0}`, 200}, {`{"margin_percent":1000}`, 200},
		{`{"margin_percent":-1}`, 400}, {`{"margin_percent":1001}`, 400},
		{`{"margin_percent":1.5}`, 400}, {`{"margin_percent":"50"}`, 400},
		{`{"margin_percent":null}`, 400}, {`{}`, 400}, {`{`, 400},
	} {
		t.Run(tc.body, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings/video-price-warning", strings.NewReader(tc.body))
			c.Request.Header.Set("Content-Type", "application/json")
			h.UpdateVideoPriceWarning(c)
			require.Equal(t, tc.status, w.Code)
			if tc.status == 200 {
				require.Contains(t, w.Body.String(), tc.body[1:len(tc.body)-1])
			} else {
				require.Contains(t, w.Body.String(), "利润预警线须为 0 到 1000 之间的整数")
				require.Equal(t, "1000", repo.values[service.SettingKeyVideoPriceWarningMarginPercent])
			}
		})
	}
}
