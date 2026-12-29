//go:build unit && !red_old

package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/service/ticket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type ticketHandlerRepo struct {
	ticket.Repository
	cmd    ticket.Command
	actor  ticket.Actor
	reject bool
}

func (r *ticketHandlerRepo) Create(_ context.Context, actor ticket.Actor, cmd ticket.Command) (ticket.Result, error) {
	r.cmd = cmd
	r.actor = actor
	if r.reject {
		return ticket.Result{Limit: []ticket.Reference{{ID: 1}, {ID: 2}, {ID: 3}}}, nil
	}
	return ticket.Result{ID: 13, Status: ticket.Open, Version: 17}, nil
}

func (r *ticketHandlerRepo) Image(_ context.Context, a ticket.Actor, id, msg int64, key string) (ticket.Image, error) {
	if id == 13 && msg == 17 && (a.Admin || a.ID == r.actor.ID) && key == r.cmd.Images[0].ID {
		return r.cmd.Images[0], nil
	}
	return ticket.Image{}, ticket.ErrNotFound
}

func TestTicketWebRoutes(t *testing.T) {
	repo := &ticketHandlerRepo{}
	dir := t.TempDir()
	files := ticket.NewFiles(dir)
	handler := NewTicketHandler(repo, files, nil, nil, nil)
	router := gin.New()
	var site *service.PartnerHost
	var actorID int64 = 1
	method := ""
	router.Use(func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: actorID})
		if site != nil {
			c.Request = c.Request.WithContext(service.WithPartnerHost(c.Request.Context(), site))
		}
		c.Set("auth_method", method)
	})
	handler.Register(router.Group("/user"), false)
	handler.RegisterOwner(router.Group("/user"))
	handler.Register(router.Group("/admin"), true)
	body := bytes.Buffer{}
	form := multipart.NewWriter(&body)
	require.NoError(t, form.WriteField("command", `{"action":"create","request_id":"test","title":"Help"}`))
	upload, err := form.CreateFormFile("images", "test.png")
	require.NoError(t, err)
	var screenshot bytes.Buffer
	require.NoError(t, png.Encode(&screenshot, image.NewRGBA(image.Rect(0, 0, 3, 3))))
	_, err = upload.Write(screenshot.Bytes())
	require.NoError(t, err)
	require.NoError(t, form.Close())
	post := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/user/tickets", bytes.NewReader(body.Bytes()))
		req.Header.Set("Content-Type", form.FormDataContentType())
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	for _, credential := range []string{service.AuditAuthMethodAdminAPIKey, service.AuditAuthMethodMCPOAuth} {
		method = credential
		require.Equal(t, http.StatusForbidden, post().Code)
	}
	method = ""
	repo.reject = true
	res := post()
	require.Equal(t, http.StatusOK, res.Code)
	_, err = files.Open(repo.cmd.Images[0].ID, time.Now())
	require.ErrorIs(t, err, ticket.ErrMissing)
	repo.reject = false
	res = post()
	require.Equal(t, http.StatusOK, res.Code)
	require.Equal(t, int64(1), repo.actor.ID)
	require.False(t, repo.actor.Admin)
	var data struct {
		Data ticket.Result `json:"data"`
	}
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &data))
	require.Equal(t, int64(13), data.Data.ID)
	path := "/tickets/13/messages/17/images/" + repo.cmd.Images[0].ID
	read := func(prefix string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, prefix+path, nil))
		return w
	}
	require.Equal(t, screenshot.Bytes(), read("/user").Body.Bytes())
	actorID = 2
	require.Equal(t, http.StatusNotFound, read("/user").Code)
	method = service.AuditAuthMethodAdminAPIKey
	require.Equal(t, http.StatusForbidden, read("/admin").Code)
	method = service.AuditAuthMethodJWT
	require.Equal(t, screenshot.Bytes(), read("/admin").Body.Bytes())

	site = &service.PartnerHost{ID: 73}
	require.Equal(t, http.StatusNotFound, read("/admin").Code)
	require.Equal(t, http.StatusNotFound, read("/user/partner").Code)
	actorID = 1
	require.Equal(t, http.StatusOK, post().Code)
	require.EqualValues(t, 73, repo.actor.SiteID)
	require.False(t, repo.actor.Staff())
	site = nil
	method = service.AuditAuthMethodMCPOAuth
	require.Equal(t, http.StatusForbidden, read("/user/partner").Code)
}
