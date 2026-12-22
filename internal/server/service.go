package server

import (
	"context"
	"fmt"
	"runtime/debug"
	"strings"
	"time"

	"github.com/descope/authzcache/internal/cctx"
	se "github.com/descope/authzcache/pkg/authzcache/errors"
	authzcv1 "github.com/descope/authzcache/pkg/authzcache/proto/v1"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// maxRequestSize limits the protobuf size of a request. The JSON body of many small tuples is much bigger.
const maxRequestSize = 4 << 20

// service runs every API method through call. It embeds the Unsafe interface so that a new method can't be forgotten here.
type service struct {
	authzcv1.UnsafeAuthzCacheServer
	next authzcv1.AuthzCacheServer
}

func (s service) CreateFGASchema(ctx context.Context, req *authzcv1.SaveDSLSchemaRequest) (*authzcv1.SaveDSLSchemaResponse, error) {
	return call(ctx, req, s.next.CreateFGASchema)
}

func (s service) CreateFGARelations(ctx context.Context, req *authzcv1.CreateTuplesRequest) (*authzcv1.CreateTuplesResponse, error) {
	return call(ctx, req, s.next.CreateFGARelations)
}

func (s service) DeleteFGARelations(ctx context.Context, req *authzcv1.DeleteTuplesRequest) (*authzcv1.DeleteTuplesResponse, error) {
	return call(ctx, req, s.next.DeleteFGARelations)
}

func (s service) Check(ctx context.Context, req *authzcv1.CheckRequest) (*authzcv1.CheckResponse, error) {
	return call(ctx, req, s.next.Check)
}

func (s service) WhoCanAccess(ctx context.Context, req *authzcv1.WhoCanAccessRequest) (*authzcv1.WhoCanAccessResponse, error) {
	return call(ctx, req, s.next.WhoCanAccess)
}

func (s service) WhatCanTargetAccess(ctx context.Context, req *authzcv1.WhatCanTargetAccessRequest) (*authzcv1.WhatCanTargetAccessResponse, error) {
	return call(ctx, req, s.next.WhatCanTargetAccess)
}

type request interface {
	proto.Message
	Validate() error
}

// call validates the request and runs its handler, turning a panic into an error
func call[Req request, Res any](ctx context.Context, req Req, handler func(context.Context, Req) (*Res, error)) (res *Res, err error) {
	start := time.Now()
	fullMethod, _ := runtime.RPCMethod(ctx) // e.g. /authzcv1.AuthzCache/Check
	_, method, _ := strings.Cut(fullMethod, ".")
	// The caller's disconnect or timeout must not stop a write midway, nor the cache polling that a first request starts
	ctx = cctx.WithLogFields(context.WithoutCancel(ctx), map[string]any{"MTD": method})

	defer func() {
		if p := recover(); p != nil {
			cctx.Logger(ctx).Error().
				Str("recovery_stack", string(debug.Stack())).
				Str("recovery_panic", fmt.Sprintf("%+v", p)).
				Str("recovery_method", fullMethod).
				Msg("Server call caused a panic")
			res, err = nil, se.ServicePanic.New("")
		}
		if err != nil {
			logFailure(ctx, fullMethod, start, err)
		}
	}()

	if size := proto.Size(req); size > maxRequestSize {
		return nil, status.Errorf(codes.ResourceExhausted, "Payload is %d bytes which exceeds the maximum of %d bytes", size, maxRequestSize)
	}
	if err := req.Validate(); err != nil {
		return nil, se.ValidationFailure.NewWithLog(cctx.Logger(ctx).Warn(), nil, err.Error())
	}
	return handler(ctx, req)
}

// logFailure writes the summary line of a failed call. Log queries depend on its field names.
func logFailure(ctx context.Context, fullMethod string, start time.Time, err error) {
	serviceName, method, _ := strings.Cut(strings.TrimPrefix(fullMethod, "/"), "/")
	duration := time.Since(start)
	cctx.Logger(ctx).Info().
		Str("grpc.service", serviceName).
		Str("grpc.method", method).
		Str("grpc.method_type", "unary").
		Str("grpc.start_time", start.Format(time.RFC3339)).
		Int64("grpc.duration_ms", duration.Milliseconds()).
		Str("grpc.duration", duration.String()).
		Str("grpc.code", "error").
		Str("grpc.error", err.Error()).
		Send()
}
