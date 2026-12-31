// Package cctx keeps the logger and the project ID of a request in its context.
package cctx

import (
	"context"
	"runtime/debug"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
)

// unknownProjectID stands for a missing project ID
const unknownProjectID = "unknown"

type projectIDKey struct{}

func init() {
	zerolog.TimeFieldFormat = time.RFC3339Nano
}

func Logger(ctx context.Context) *zerolog.Logger {
	return zerolog.Ctx(ctx)
}

// WithLogFields adds the fields to every log line written with the returned context
func WithLogFields(ctx context.Context, fields map[string]any) context.Context {
	return Logger(ctx).With().Fields(fields).Logger().WithContext(ctx)
}

func AddProjectID(ctx context.Context, projectID string) context.Context {
	ctx = context.WithValue(ctx, projectIDKey{}, projectID)
	return WithLogFields(ctx, map[string]any{"PRID": ProjectID(ctx)})
}

func ProjectID(ctx context.Context) string {
	if projectID, _ := ctx.Value(projectIDKey{}).(string); projectID != "" {
		return projectID
	}
	return unknownProjectID
}

// Go runs f in a goroutine whose panics are logged instead of crashing the process
func Go(ctx context.Context, f func(context.Context)) {
	ctx = WithLogFields(ctx, map[string]any{"GID": uuid.NewString()})
	go func() {
		defer func() {
			if r := recover(); r != nil {
				Logger(ctx).Error().Interface("recovery_panic", r).Msg(string(debug.Stack()))
			}
		}()
		f(ctx)
	}()
}
