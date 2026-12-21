package slogctx

import (
	"context"
	"log/slog"
)

type key struct{}

// WithLogger returns a copy of ctx with the given logger stored in it.
func WithLogger(ctx context.Context, l *slog.Logger) context.Context {
	return context.WithValue(ctx, key{}, l)
}

// FromContext retrieves the logger stored in ctx. If none is present, it
// returns slog.Default().
func FromContext(ctx context.Context) *slog.Logger {
	if l, ok := ctx.Value(key{}).(*slog.Logger); ok && l != nil {
		return l
	}
	return slog.Default()
}

// UnattendedKey is the attribute key set by Unattended.
const UnattendedKey = "unattended"

// Unattended marks a log entry as coming from work whose failure nobody is
// told about otherwise: background jobs, or a problem in a request that still
// succeeds. Error entries carrying it are pushed as notifications (see
// internal/notify).
func Unattended() slog.Attr {
	return slog.Bool(UnattendedKey, true)
}
