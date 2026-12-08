//go:build integration && !red_old

package repository

import "github.com/Wei-Shaw/sub2api/internal/service"

// Keep normal tests type-checked against the current constructor.
var newAdminServiceForTest = service.NewAdminService
