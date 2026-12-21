package handler

import "github.com/Wei-Shaw/sub2api/internal/service"

func normalizeCodexUntrustedContext(body []byte) ([]byte, bool) {
	return service.NormalizeCodexUntrustedContext(body)
}
