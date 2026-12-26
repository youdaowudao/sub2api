//go:build unit && !red_old

package handler

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/model"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestCompositeNoAccountRuleKeepsOtherClassifications(t *testing.T) {
	group := &service.Group{Platform: service.PlatformComposite}
	status := http.StatusBadRequest
	message := "No upstream account is currently available for this model."
	responses := service.NewErrorPassthroughService(&errorPassthroughRepoStub{rules: []*model.ErrorPassthroughRule{
		{Enabled: true, Priority: 1, MatchMode: model.MatchModeAll, ErrorCodes: []int{503}, ResponseCode: &status},
		{Enabled: true, Priority: 2, MatchMode: model.MatchModeAll, Keywords: []string{"composite_no_available_accounts"},
			Platforms: []string{service.PlatformZhipu}, ResponseCode: &status, CustomMessage: &message},
	}}, nil)

	for _, tt := range []struct {
		name         string
		selectionErr error
		status       int
		wantRewrite  bool
	}{
		{"candidate found in pool", service.ErrNoAvailableAccounts, http.StatusServiceUnavailable, true},
		{"scheduler lookup failure", fmt.Errorf("account store unavailable"), http.StatusServiceUnavailable, false},
		{"unsupported model", service.ErrNoAvailableAccounts, http.StatusNotFound, false},
		{"already classified as rate limited", service.ErrNoAvailableAccounts, http.StatusTooManyRequests, false},
		{"unknown upstream", fmt.Errorf("supplier 503"), http.StatusServiceUnavailable, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := newTestGinContextWithRequest()
			ctx := service.WithCompositeCandidatePlatforms(c.Request.Context(), []string{service.PlatformDeepseek, service.PlatformZhipu})
			c.Request = c.Request.WithContext(ctx)
			service.BindErrorPassthroughService(c, responses)
			original := noAccountErrorClassification{Status: tt.status, Message: "default message", RetryAfterSeconds: 30}
			original.applyRetryAfter(c)
			got := customizeCompositeNoAccountResponse(c, group, tt.selectionErr, original)
			if tt.wantRewrite {
				require.Equal(t, status, got.Status)
				require.Equal(t, message, got.Message)
				require.Empty(t, c.Writer.Header().Get("Retry-After"))
				return
			}
			require.Equal(t, original, got)
			if tt.status == http.StatusTooManyRequests {
				require.Equal(t, "30", c.Writer.Header().Get("Retry-After"))
			}
		})
	}
}
