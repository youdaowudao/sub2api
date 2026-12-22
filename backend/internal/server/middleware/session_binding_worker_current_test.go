//go:build !red_old

package middleware

import (
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func supervisedSessionBindingForTest(cfg *config.Config, settings *service.SettingService) gin.HandlerFunc {
	return SessionBindingContext(cfg, settings)
}
