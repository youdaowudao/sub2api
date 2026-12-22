//go:build !red_old

package handler

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestSystemOneGroupAllowed(t *testing.T) {
	newKey := func(platform string) *service.APIKey {
		groupID := int64(9)
		return &service.APIKey{ID: 4, UserID: 5, GroupID: &groupID, Group: &service.Group{ID: groupID, Platform: platform}}
	}
	newContext := func(t *testing.T, resolvedPlatform string) *gin.Context {
		t.Helper()
		c, _ := newSystemOneHandlerContext(validSystemOneHandlerBody)
		if resolvedPlatform != "" {
			c.Request = c.Request.WithContext(service.WithResolvedTargetPlatform(c.Request.Context(), resolvedPlatform))
		}
		return c
	}

	for _, tc := range []struct {
		name             string
		groupPlatform    string
		resolvedPlatform string
		want             bool
	}{
		{name: "typesafe group", groupPlatform: service.PlatformTypeSafe, want: true},
		{name: "ollama cloud group", groupPlatform: service.PlatformOllamaCloud, want: true},
		{name: "openai group", groupPlatform: service.PlatformOpenAI, want: false},
		{name: "composite resolved typesafe", groupPlatform: service.PlatformComposite, resolvedPlatform: service.PlatformTypeSafe, want: true},
		{name: "composite resolved ollama cloud", groupPlatform: service.PlatformComposite, resolvedPlatform: service.PlatformOllamaCloud, want: true},
		{name: "composite resolved openai", groupPlatform: service.PlatformComposite, resolvedPlatform: service.PlatformOpenAI, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newContext(t, tc.resolvedPlatform)
			require.Equal(t, tc.want, systemOneGroupAllowed(c, newKey(tc.groupPlatform), "clef-2"))
		})
	}
}
