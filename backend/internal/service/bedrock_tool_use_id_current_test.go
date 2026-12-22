//go:build !red_old

package service

import (
	"github.com/stretchr/testify/require"
	"math/rand"
	"testing"
)

func TestSanitizeBedrockToolUseIDMatchesLegacyRegex(t *testing.T) {
	rng := rand.New(rand.NewSource(99))
	fixed := []string{
		"",
		"toolu_01AbCd-99",
		"toolu.01:ab@cd/ef\ngh\tij",
		"toolu_你好🙂_end",
		string([]byte{'a', 0xff, 0xfe, 'b', 0xe2, 0x28, 0xa1, 0xf0, 0x9f, 0x98, '-'}),
	}
	for _, s := range fixed {
		want := legacyBedrockToolUseIDRe.ReplaceAllString(s, "_")
		got := sanitizeBedrockToolUseID(s)
		require.Equal(t, want, got)
	}
	for i := 0; i < 1000; i++ {
		buf := make([]byte, rng.Intn(40))
		for j := range buf {
			buf[j] = byte(rng.Intn(256))
		}
		s := string(buf)
		want := legacyBedrockToolUseIDRe.ReplaceAllString(s, "_")
		got := sanitizeBedrockToolUseID(s)
		require.Equal(t, want, got, "case %d bytes=%x", i, buf)
	}
}
