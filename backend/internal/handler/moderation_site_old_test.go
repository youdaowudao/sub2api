//go:build red_old

package handler

import "context"

// The main baseline only knows the main site's moderation records.
func testModerationSiteID(context.Context) int64 { return 0 }
