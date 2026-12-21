//go:build !red_old

package handler

import "github.com/Wei-Shaw/sub2api/internal/service"

func validCodexAutomationHeartbeat(value string) bool {
	return service.ValidCodexAutomationHeartbeat(value)
}
