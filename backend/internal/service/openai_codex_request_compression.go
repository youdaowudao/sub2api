package service

import "context"

type codexRequestCompressionKey struct{}

// WithCodexRequestCompression passes an account's opt-in to the final HTTP
// transport, after plugin handling and before per-attempt address/body checks.
func WithCodexRequestCompression(ctx context.Context, enabled bool) context.Context {
	return context.WithValue(ctx, codexRequestCompressionKey{}, enabled)
}

func CodexRequestCompressionEnabled(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	enabled, _ := ctx.Value(codexRequestCompressionKey{}).(bool)
	return enabled
}
