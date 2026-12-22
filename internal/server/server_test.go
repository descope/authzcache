package server

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/descope/authzcache/internal/cctx"
	se "github.com/descope/authzcache/pkg/authzcache/errors"
	authzcv1 "github.com/descope/authzcache/pkg/authzcache/proto/v1"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The contract tests cover the server end to end. These cover the cases they can't reach over HTTP, and run in process,
// so that they count for the coverage check.

// fakeAPI answers every call with the result of handle, which gets the context that the API would get
type fakeAPI struct {
	authzcv1.UnimplementedAuthzCacheServer
	handle func(ctx context.Context) error
}

func (f fakeAPI) CreateFGASchema(ctx context.Context, _ *authzcv1.SaveDSLSchemaRequest) (*authzcv1.SaveDSLSchemaResponse, error) {
	return &authzcv1.SaveDSLSchemaResponse{}, f.handle(ctx)
}

func (f fakeAPI) CreateFGARelations(ctx context.Context, _ *authzcv1.CreateTuplesRequest) (*authzcv1.CreateTuplesResponse, error) {
	return &authzcv1.CreateTuplesResponse{}, f.handle(ctx)
}

func (f fakeAPI) DeleteFGARelations(ctx context.Context, _ *authzcv1.DeleteTuplesRequest) (*authzcv1.DeleteTuplesResponse, error) {
	return &authzcv1.DeleteTuplesResponse{}, f.handle(ctx)
}

func (f fakeAPI) Check(ctx context.Context, _ *authzcv1.CheckRequest) (*authzcv1.CheckResponse, error) {
	return &authzcv1.CheckResponse{}, f.handle(ctx)
}

func (f fakeAPI) WhoCanAccess(ctx context.Context, _ *authzcv1.WhoCanAccessRequest) (*authzcv1.WhoCanAccessResponse, error) {
	return &authzcv1.WhoCanAccessResponse{}, f.handle(ctx)
}

func (f fakeAPI) WhatCanTargetAccess(ctx context.Context, _ *authzcv1.WhatCanTargetAccessRequest) (*authzcv1.WhatCanTargetAccessResponse, error) {
	return &authzcv1.WhatCanTargetAccessResponse{}, f.handle(ctx)
}

const (
	schemaPath = "/v1/mgmt/fga/schema"
	schemaBody = `{"dsl":"x"}`
)

// send runs one request through the full handler, and returns the response and the logs
func send(t *testing.T, handle func(ctx context.Context) error, path, body string, header map[string]string) (*httptest.ResponseRecorder, string) {
	logs := &strings.Builder{}
	ctx := zerolog.New(logs).WithContext(t.Context())
	handler, err := newHandler(ctx, fakeAPI{handle: handle}, &atomic.Bool{})
	require.NoError(t, err)
	r := httptest.NewRequestWithContext(ctx, http.MethodPost, path, strings.NewReader(body))
	for k, v := range header {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w, logs.String()
}

func TestEveryMethod(t *testing.T) {
	const tuples = `{"tuples":[{"resource":"r","resourceType":"doc","relation":"owner","target":"u"}]}`
	for path, body := range map[string]string{
		schemaPath:                      schemaBody,
		"/v1/mgmt/fga/relations":        tuples,
		"/v1/mgmt/fga/relations/delete": tuples,
		"/v1/mgmt/fga/check":            tuples,
		"/v1/mgmt/authz/re/who":         `{"resource":"r","relationDefinition":"owner","namespace":"doc"}`,
		"/v1/mgmt/authz/re/targetall":   `{"target":"u"}`,
	} {
		t.Run(path, func(t *testing.T) {
			w, _ := send(t, func(context.Context) error { return nil }, path, body, nil)
			assert.Equal(t, http.StatusOK, w.Code, w.Body)

			w, logs := send(t, func(context.Context) error { panic("boom") }, path, body, nil)
			assert.Equal(t, http.StatusInternalServerError, w.Code)
			assert.Contains(t, w.Body.String(), `"errorCode":"E010008"`)
			assert.NotContains(t, w.Body.String(), "boom")
			assert.Contains(t, logs, `"recovery_panic":"boom"`)
		})
	}
}

func TestRejectedBeforeTheAPI(t *testing.T) {
	for name, tt := range map[string]struct {
		body   string
		status int
		code   string
	}{
		"invalid":   {`{}`, http.StatusBadRequest, "E011003"},
		"malformed": {`{bad`, http.StatusBadRequest, "E011001"},
		"oversized": {`{"dsl":"` + strings.Repeat("a", maxRequestSize+1) + `"}`, http.StatusRequestEntityTooLarge, "E011005"},
	} {
		t.Run(name, func(t *testing.T) {
			w, _ := send(t, func(context.Context) error {
				assert.Fail(t, "the request reached the API")
				return nil
			}, schemaPath, tt.body, nil)
			assert.Equal(t, tt.status, w.Code)
			assert.Contains(t, w.Body.String(), tt.code)
		})
	}
}

func TestInternalErrorsHideTheirType(t *testing.T) {
	w, logs := send(t, func(context.Context) error { return http.ErrServerClosed }, schemaPath, schemaBody, nil)
	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.JSONEq(t, `{"errorCode":"E010009","errorDescription":"Unknown server error"}`, w.Body.String())
	assert.Contains(t, logs, `"internal_error":true`)

	w, _ = send(t, func(context.Context) error { return se.InternalError.New("details") }, schemaPath, schemaBody, nil)
	assert.JSONEq(t, `{"errorCode":"E011011","errorDescription":"Internal server error","errorMessage":"details","message":"details"}`, w.Body.String())
}

// A first request also starts the polling that keeps the cache fresh, so its timeout must not reach the API
func TestCallerTimeoutIsIgnored(t *testing.T) {
	w, _ := send(t, func(ctx context.Context) error {
		_, hasDeadline := ctx.Deadline()
		assert.False(t, hasDeadline)
		return nil
	}, schemaPath, schemaBody, map[string]string{"Grpc-Timeout": "1S"})
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestProjectIDFromToken(t *testing.T) {
	accessKey := "K" + strings.Repeat("a", 80)
	for authorization, want := range map[string]string{
		"":                          "unknown",
		"Basic P1":                  "unknown",
		"Bearer ":                   "unknown",
		"Bearer P1":                 "P1",
		"Bearer P1:key":             "P1",
		"Bearer P1:jwt:key":         "P1",
		"Bearer P1:" + accessKey:    "P1",
		"Bearer " + accessKey:       "unknown", // the key must not be used as an ID, IDs are logged
		"Bearer P1:key Bearer P2:k": "unknown",
		// only letters, digits, - and _ are part of an ID, it is used in URLs
		"Bearer P/1:k":   "unknown",
		"Bearer P?1:k":   "unknown",
		"Bearer P#1:k":   "unknown",
		"Bearer P@1:k":   "unknown",
		"Bearer P.1:k":   "unknown",
		"Bearer P\t1:k":  "unknown",
		"Bearer P\xe9:k": "unknown",
		"Bearer P_1-a:k": "P_1-a",
	} {
		t.Run(authorization, func(t *testing.T) {
			_, logs := send(t, func(ctx context.Context) error {
				assert.Equal(t, want, cctx.ProjectID(ctx))
				cctx.Logger(ctx).Info().Msg("called")
				return nil
			}, schemaPath, schemaBody, map[string]string{"Authorization": authorization})
			assert.Contains(t, logs, `"PRID":"`+want+`"`)
			assert.NotContains(t, logs, accessKey)
		})
	}
}

func TestRequestID(t *testing.T) {
	const ray, nginxID = "0123456789abcdef-TLV", "0123456789abcdef0123456789abcdef"
	log := func(ctx context.Context) error {
		cctx.Logger(ctx).Info().Msg("called")
		return nil
	}
	_, logs := send(t, log, schemaPath, schemaBody, map[string]string{"Cf-Ray": ray, "X-Nginx-Request-ID": nginxID})
	assert.Contains(t, logs, `"RID":"`+ray+`"`)
	assert.Contains(t, logs, `"cf-ray":"`+ray+`"`)
	_, logs = send(t, log, schemaPath, schemaBody, map[string]string{"X-Nginx-Request-ID": nginxID})
	assert.Contains(t, logs, `"RID":"`+nginxID+`"`)
	_, logs = send(t, log, schemaPath, schemaBody, map[string]string{"X-Nginx-Request-ID": "chosen"})
	assert.NotContains(t, logs, "chosen")
	assert.Contains(t, logs, `"RID":"`)
}

func TestRun(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	_, port, err := net.SplitHostPort(l.Addr().String())
	require.NoError(t, err)
	t.Setenv("HTTP_PORT", port)
	t.Setenv("GIT_SHA", "sha")
	t.Setenv("GRACEFUL_SHUTDOWN_DRAIN_TIMEOUT", "5")

	assert.Error(t, Run(t.Context(), fakeAPI{}), "the port is taken")
	require.NoError(t, l.Close())
	assert.Error(t, CheckHealth(), "nothing is listening")

	ctx, stop := context.WithCancel(t.Context())
	stopped := make(chan error, 1)
	go func() { stopped <- Run(ctx, fakeAPI{}) }()
	require.Eventually(t, func() bool { return CheckHealth() == nil }, 5*time.Second, 10*time.Millisecond)
	stop()
	assert.NoError(t, <-stopped)
	assert.Error(t, CheckHealth(), "still listening")
}

func TestReadiness(t *testing.T) {
	var draining atomic.Bool
	handler, err := newHandler(t.Context(), fakeAPI{}, &draining)
	require.NoError(t, err)
	get := func(path string) int {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w.Code
	}
	assert.Equal(t, http.StatusOK, get("/readyz"))
	draining.Store(true)
	assert.Equal(t, http.StatusServiceUnavailable, get("/readyz"))
	assert.Equal(t, http.StatusOK, get("/livez"))
	assert.Equal(t, http.StatusNotFound, get(schemaPath))
}
