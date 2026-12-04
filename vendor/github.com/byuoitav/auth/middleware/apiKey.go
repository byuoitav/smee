package middleware

import (
	"context"
)

type contextKey int

const _avAPIKeyContextKey = 0

// GetAVAPIKey gets an AV API key from a context if it exists
func GetAVAPIKey(ctx context.Context) (string, bool) {
	apiKey, ok := ctx.Value(_avAPIKeyContextKey).(string)
	return apiKey, ok
}
