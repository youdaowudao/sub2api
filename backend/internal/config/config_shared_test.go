package config

import (
	"strings"
	"testing"

	"github.com/spf13/viper"
)

// Shared fixtures stay visible in both normal tests and the old-source RED run.
func resetViperWithJWTSecret(t *testing.T) {
	t.Helper()
	viper.Reset()
	t.Cleanup(viper.Reset)
	t.Setenv("CONFIG_FILE", "")
	t.Setenv("DATA_DIR", "")
	t.Setenv("JWT_SECRET", strings.Repeat("x", 32))
	stubMemoryLimit(t, 0)
}

func stubMemoryLimit(t *testing.T, limit uint64) {
	t.Helper()
	original := detectMemoryLimitBytes
	detectMemoryLimitBytes = func() uint64 { return limit }
	t.Cleanup(func() { detectMemoryLimitBytes = original })
}
