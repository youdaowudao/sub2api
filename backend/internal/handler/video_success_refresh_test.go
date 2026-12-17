//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type videoStatsTestUpstream struct {
	service.HTTPUpstream
	hosts []string
}

func (u *videoStatsTestUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	u.hosts = append(u.hosts, req.URL.Hostname())
	body := `{"success":true,"data":{"models":[{"model_name":"video","success_rate":90}]}}`
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestVideoSuccessRefreshOneSavedDomain(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{}
	settings := service.NewSettingService(&toggleSettingRepo{values: map[string]string{}}, cfg)
	require.NoError(t, settings.SaveVideoSuccessSource(context.Background(), service.VideoSuccessSource{
		Sites: []service.VideoStatsSiteInput{
			{Host: "first.example.test", Metric: "success"},
			{Host: "second.example.test", Metric: "success"},
		},
	}))
	upstream := &videoStatsTestUpstream{}
	gateway := service.NewOpenAIGatewayService(nil, nil, nil, nil, nil, nil, nil, cfg, nil, nil,
		nil, nil, nil, upstream, nil, nil, nil, nil, nil, nil, settings, nil)
	h := NewModelPlazaHandler(service.ProvideModelPlazaService(nil, nil, nil, nil, nil, gateway), nil, settings)
	refresh := func(host string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/video-success/refresh", strings.NewReader(`{"host":"`+host+`"}`))
		h.VideoSuccessSource(c)
		return w
	}
	w := refresh("second.example.test")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, []string{"second.example.test"}, upstream.hosts)
	var reply struct {
		Data service.VideoSuccessSourceView
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &reply))
	require.False(t, reply.Data.Enabled)
	require.Len(t, reply.Data.Sites, 2)
	require.Nil(t, reply.Data.Sites[0].LastAt)
	require.Equal(t, "success", reply.Data.Sites[1].LastResult)

	w = refresh("unsaved.example.test")
	require.Equal(t, http.StatusBadRequest, w.Code)
	require.Equal(t, []string{"second.example.test"}, upstream.hosts)
}
