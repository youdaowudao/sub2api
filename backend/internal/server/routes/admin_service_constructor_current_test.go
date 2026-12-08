//go:build unit && !red_old

package routes

import "github.com/Wei-Shaw/sub2api/internal/service"

// Keep normal tests type-checked against the current constructor.
var newAdminServiceForTest = service.NewAdminService
