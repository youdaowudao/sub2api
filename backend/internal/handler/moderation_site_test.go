//go:build !red_old

package handler

import (
	"context"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func testModerationSiteID(ctx context.Context) int64 { return service.PartnerSiteID(ctx) }
