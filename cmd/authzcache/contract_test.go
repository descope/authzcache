package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The tests in this file run the real server in its own process and talk to it only over HTTP, so they describe
// what callers, Kubernetes probes and log queries rely on, whatever the server is built with. Env var names, headers
// and log fields are spelled out as plain strings on purpose: renaming a constant must not change the contract.

const (
	serverProcessEnv = "TEST_AUTHZCACHE_SERVER_PROCESS"
	testMgmtKey      = "test-mgmt-key"
	testGitSha       = "test-git-sha"
	checkPath        = "/v1/mgmt/fga/check"
	schemaPath       = "/v1/mgmt/fga/schema"
)

// TestMain lets the test binary double as the authzcache binary: with serverProcessEnv set it runs main() with the
// given command line arguments instead of the tests.
func TestMain(m *testing.M) {
	if os.Getenv(serverProcessEnv) != "" {
		main()
		return
	}
	os.Exit(m.Run())
}

// descopeRequest is a request that authzcache sent to the fake Descope API
type descopeRequest struct {
	path   string
	header http.Header
	body   string
}

// fakeDescope stands in for the Descope API that authzcache calls through go-sdk. Paths without a handler return {},
// which is enough for the SDK's own background calls (license handshake, remote changes poll).
type fakeDescope struct {
	*httptest.Server
	mu       sync.Mutex
	handlers map[string]http.HandlerFunc
	requests []descopeRequest
}

func newFakeDescope(t *testing.T) *fakeDescope {
	f := &fakeDescope{handlers: map[string]http.HandlerFunc{}}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.requests = append(f.requests, descopeRequest{path: r.URL.Path, header: r.Header.Clone(), body: string(body)})
		handler := f.handlers[r.URL.Path]
		f.mu.Unlock()
		if handler == nil {
			handler = respond(http.StatusOK, `{}`)
		}
		handler(w, r)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeDescope) handle(path string, handler http.HandlerFunc) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.handlers[path] = handler
}

// lastRequest returns the newest request to the path that was sent for the project
func (f *fakeDescope) lastRequest(t *testing.T, path, projectID string) descopeRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.requests) - 1; i >= 0; i-- {
		if r := f.requests[i]; r.path == path && r.header.Get("Authorization") == "Bearer "+projectID+":"+testMgmtKey {
			return r
		}
	}
	require.Failf(t, "request not found", "authzcache sent no %s request for project %s", path, projectID)
	return descopeRequest{}
}

// received reports whether authzcache sent any request for the project
func (f *fakeDescope) received(projectID string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.ContainsFunc(f.requests, func(r descopeRequest) bool {
		return strings.HasPrefix(r.header.Get("Authorization"), "Bearer "+projectID+":")
	})
}

func respond(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

// logBuffer collects the server's output, which the server writes while the test reads it
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type testServer struct {
	url  string
	env  []string
	cmd  *exec.Cmd
	logs *logBuffer
}

func freePort(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = l.Close() }()
	_, port, err := net.SplitHostPort(l.Addr().String())
	require.NoError(t, err)
	return port
}

func serverCommand(ctx context.Context, env []string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, os.Args[0], args...) // #nosec G204 G702 -- test binary
	cmd.Env = env
	return cmd
}

// startServer runs authzcache against the fake Descope API and waits until it is live
func startServer(t *testing.T, descope *fakeDescope, extraEnv ...string) *testServer {
	httpPort := freePort(t)
	s := &testServer{
		url:  "http://127.0.0.1:" + httpPort,
		logs: &logBuffer{},
		// a minimal env, so that the developer's own env vars don't change the results
		env: append([]string{
			serverProcessEnv + "=1",
			"APP_ENV=contract", // any value but "local", which loads the repo's dev env files
			"SERVICE_NAME=authzcacheservice",
			"GIT_SHA=" + testGitSha,
			"HTTP_PORT=" + httpPort,
			"GRPC_PORT=" + freePort(t),
			"DESCOPE_BASE_URL=" + descope.URL,
			"DESCOPE_MANAGEMENT_KEY=" + testMgmtKey,
			"AUTHZCACHE_METRICS_REPORT_ENABLED=FALSE",
		}, extraEnv...),
	}
	if slices.Contains(extraEnv, "GRPC_GATEWAY_TLS_SERVER_ENABLED=true") {
		s.url = "https" + strings.TrimPrefix(s.url, "http")
	}
	s.cmd = serverCommand(context.Background(), s.env)
	s.cmd.Stdout = s.logs
	s.cmd.Stderr = s.logs // panics and race reports
	require.NoError(t, s.cmd.Start())
	t.Cleanup(func() {
		_ = s.cmd.Process.Kill()
		_ = s.cmd.Wait()
		if t.Failed() {
			t.Logf("server logs:\n%s", s.logs)
		}
	})
	require.Eventually(t, func() bool {
		res, err := testClient.Get(s.url + "/livez")
		if err != nil {
			return false
		}
		_ = res.Body.Close()
		return res.StatusCode == http.StatusOK
	}, time.Minute, 50*time.Millisecond, "server did not start")
	return s
}

// testClient accepts the self-signed certificate of the TLS test
var testClient = &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}} // #nosec G402 -- test client

type testResponse struct {
	status int
	header http.Header
	body   string
}

func (s *testServer) do(t *testing.T, method, path, body string, header map[string]string) testResponse {
	req, err := http.NewRequestWithContext(t.Context(), method, s.url+path, strings.NewReader(body))
	require.NoError(t, err)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	res, err := testClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = res.Body.Close() }()
	resBody, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	return testResponse{status: res.StatusCode, header: res.Header, body: string(resBody)}
}

// post sends an API request the way go-sdk does, with the project ID and a key in the bearer token
func (s *testServer) post(t *testing.T, path, projectID, body string) testResponse {
	return s.do(t, http.MethodPost, path, body, map[string]string{"Authorization": "Bearer " + projectID + ":caller-key"})
}

// findLog waits for a log line that has all the given field values
func (s *testServer) findLog(t *testing.T, fields map[string]any) map[string]any {
	var found map[string]any
	require.Eventually(t, func() bool {
	lines:
		for line := range strings.Lines(s.logs.String()) {
			var entry map[string]any
			if json.Unmarshal([]byte(line), &entry) != nil { //nolint:forbidigo // no backend helpers here
				continue
			}
			for k, v := range fields {
				if entry[k] != v {
					continue lines
				}
			}
			found = entry
			return true
		}
		return false
	}, 5*time.Second, 20*time.Millisecond, "no log line with %v", fields)
	return found
}

func TestContractAPI(t *testing.T) {
	descope := newFakeDescope(t)
	s := startServer(t, descope)

	const tuple = `{"resource":"r1","resourceType":"doc","relation":"owner","target":"u1","targetType":"user"}`

	tests := []struct {
		name            string
		path            string
		request         string
		descopeRequest  string // what authzcache must send to Descope for this request
		descopeResponse string
		response        string // the full response, including the empty fields that callers receive
	}{
		{
			name:            "Check",
			path:            checkPath,
			request:         `{"tuples":[` + tuple + `],"context":{"ip":"10.0.0.1","level":3,"nested":{"ok":true}}}`,
			descopeRequest:  `{"tuples":[` + tuple + `],"context":{"ip":"10.0.0.1","level":3,"nested":{"ok":true}},"listConditions":true}`,
			descopeResponse: `{"tuples":[{"tuple":` + tuple + `,"allowed":true,"info":{"direct":true,"conditional":true,"missingContext":["region"],"conditionalErr":"bad ip","factUsed":true,"trueConditions":[1],"falseConditions":[2]}}]}`,
			// the last three are for authzcache only, callers always get them empty
			response: `{"schemaVersion":"","tuples":[{"allowed":true,"tuple":` + tuple + `,"info":{
				"direct":true,"conditional":true,"missingContext":["region"],"conditionalErr":"bad ip",
				"path":null,"error":null,"factUsed":false,"trueConditions":[],"falseConditions":[]}}]}`,
		},
		{
			name:     "Check ignores unknown fields",
			path:     checkPath,
			request:  `{"addedInTheFuture":1}`,
			response: `{"tuples":[],"schemaVersion":""}`,
		},
		{
			name:           "CreateFGASchema",
			path:           schemaPath,
			request:        `{"dsl":"model AuthZ 1.0"}`,
			descopeRequest: `{"dsl":"model AuthZ 1.0"}`,
			response:       `{}`,
		},
		{
			name:           "CreateFGARelations",
			path:           "/v1/mgmt/fga/relations",
			request:        `{"tuples":[` + tuple + `]}`,
			descopeRequest: `{"tuples":[` + tuple + `]}`,
			response:       `{}`,
		},
		{
			name:           "DeleteFGARelations",
			path:           "/v1/mgmt/fga/relations/delete",
			request:        `{"tuples":[` + tuple + `]}`,
			descopeRequest: `{"tuples":[` + tuple + `]}`,
			response:       `{}`,
		},
		{
			name:            "WhoCanAccess",
			path:            "/v1/mgmt/authz/re/who",
			request:         `{"resource":"r1","relationDefinition":"owner","namespace":"doc"}`,
			descopeRequest:  `{"resource":"r1","relationDefinition":"owner","namespace":"doc"}`,
			descopeResponse: `{"targets":["u1","u2"]}`,
			response:        `{"targets":["u1","u2"]}`,
		},
		{
			name:            "WhatCanTargetAccess",
			path:            "/v1/mgmt/authz/re/targetall",
			request:         `{"target":"u1"}`,
			descopeRequest:  `{"target":"u1"}`,
			descopeResponse: `{"relations":[{"resource":"r1","relationDefinition":"owner","namespace":"doc","target":"u1"}]}`,
			response: `{"relations":[{"resource":"r1","relationDefinition":"owner","namespace":"doc","target":"u1",
				"targetSetResource":"","targetSetRelationDefinition":"","targetSetRelationDefinitionNamespace":"",
				"targetNamespace":"","query":null}]}`,
		},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			projectID := fmt.Sprintf("Papi%d", i) // each project has its own cache, so cases can't affect each other
			if tt.descopeResponse != "" {
				descope.handle(tt.path, respond(http.StatusOK, tt.descopeResponse))
			}

			res := s.post(t, tt.path, projectID, tt.request)

			assert.Equal(t, http.StatusOK, res.status)
			assert.JSONEq(t, tt.response, res.body)
			assert.Equal(t, "application/json", res.header.Get("Content-Type"))
			assert.Equal(t, "no-store, no-cache", res.header.Get("Cache-Control"))
			if tt.descopeRequest != "" {
				sent := descope.lastRequest(t, tt.path, projectID)
				assert.JSONEq(t, tt.descopeRequest, sent.body)
				assert.Equal(t, testGitSha, sent.header.Get("x-descope-authzcache-git-sha"))
			}
		})
	}
}

func TestContractErrors(t *testing.T) {
	descope := newFakeDescope(t)
	s := startServer(t, descope)

	assertError := func(t *testing.T, res testResponse, status int, body string) {
		assert.Equal(t, status, res.status)
		assert.JSONEq(t, body, res.body)
		assert.Equal(t, "application/json; charset=utf-8", res.header.Get("Content-Type"))
	}

	// authzcache keeps Descope's status, description and message, and replaces the service part of the code with its own (E17)
	for _, status := range []int{400, 401, 403, 404, 429, 500} {
		t.Run(fmt.Sprintf("relays a %d from Descope", status), func(t *testing.T) {
			descope.handle(schemaPath, respond(status, `{"errorCode":"E011001","errorDescription":"Request is invalid","errorMessage":"bad dsl"}`))
			assertError(t, s.post(t, schemaPath, "Perrors", `{"dsl":"x"}`), status,
				`{"errorCode":"E171001","errorDescription":"Request is invalid","errorMessage":"bad dsl","message":"bad dsl"}`)
		})
	}

	t.Run("relays Retry-After when Descope rate limits", func(t *testing.T) {
		descope.handle(schemaPath, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Retry-After", "30")
			// go-sdk reads Retry-After only for this error code
			respond(http.StatusTooManyRequests, `{"errorCode":"E130429","errorDescription":"Rate limit exceeded","errorMessage":"slow down"}`)(w, r)
		})
		res := s.post(t, schemaPath, "Perrors", `{"dsl":"x"}`)
		assertError(t, res, http.StatusTooManyRequests,
			`{"errorCode":"E170429","errorDescription":"Rate limit exceeded","errorMessage":"slow down","message":"slow down"}`)
		assert.Equal(t, "30", res.header.Get("Retry-After"))
	})

	t.Run("Descope is unreachable", func(t *testing.T) {
		descope.handle(schemaPath, func(http.ResponseWriter, *http.Request) {
			panic(http.ErrAbortHandler) // drops the connection without a response
		})
		res := s.post(t, schemaPath, "Perrors", `{"dsl":"x"}`)
		assert.Equal(t, http.StatusInternalServerError, res.status)
		// the message is the raw connection error, callers can't depend on its text
		assert.Contains(t, res.body, `"errorCode":"E011011","errorDescription":"Internal server error"`)
	})

	t.Run("malformed JSON", func(t *testing.T) {
		assertError(t, s.post(t, checkPath, "Perrors", `{bad`), http.StatusBadRequest,
			`{"errorCode":"E011001","errorDescription":"Request is malformed","errorMessage":"Request body must be valid json"}`)
	})

	t.Run("ignores data after the JSON body", func(t *testing.T) {
		res := s.post(t, checkPath, "Perrors", `{} trailing`)
		assert.Equal(t, http.StatusOK, res.status)
		assert.JSONEq(t, `{"tuples":[],"schemaVersion":""}`, res.body)
	})

	t.Run("wrong field type", func(t *testing.T) {
		res := s.post(t, checkPath, "Perrors", `{"tuples":"not a list"}`)
		assert.Equal(t, http.StatusBadRequest, res.status)
		assert.Contains(t, res.body, `"errorCode":"E011001"`)
	})

	// the limit is about 4MB of decoded data, which is a much bigger JSON body when it holds many small tuples
	t.Run("accepts a large batch of relations", func(t *testing.T) {
		const tuple = `{"resource":"r1","resourceType":"doc","relation":"owner","target":"u1","targetType":"user"}`
		body := `{"tuples":[` + strings.Repeat(tuple+",", 99_999) + tuple + `]}`
		require.Greater(t, len(body), 8<<20)
		assert.Equal(t, http.StatusOK, s.post(t, "/v1/mgmt/fga/relations", "Pbatch", body).status)
	})

	t.Run("rejects an oversized request", func(t *testing.T) {
		res := s.post(t, schemaPath, "Perrors", `{"dsl":"`+strings.Repeat("a", 5<<20)+`"}`)
		assert.Equal(t, http.StatusRequestEntityTooLarge, res.status)
		assert.Contains(t, res.body, `"errorCode":"E011005"`)
	})

	t.Run("recovers from a panic", func(t *testing.T) {
		// a check result without its tuple makes the handler panic. Once that is handled, this needs another way to panic.
		descope.handle(checkPath, respond(http.StatusOK, `{"tuples":[{"allowed":true}]}`))
		res := s.post(t, checkPath, "Ppanic", `{"tuples":[{"resource":"r1","resourceType":"doc","relation":"owner","target":"u1"}]}`)
		assertError(t, res, http.StatusInternalServerError, `{"errorCode":"E010008","errorDescription":"Internal server error"}`)
		assert.Equal(t, http.StatusOK, s.do(t, http.MethodGet, "/livez", "", nil).status)
		entry := s.findLog(t, map[string]any{"level": "error", "MTD": "AuthzCache/Check", "PRID": "Ppanic"})
		assert.NotEmpty(t, entry["RID"])
		assert.NotEmpty(t, entry["recovery_stack"])
	})

	t.Run("unknown path", func(t *testing.T) {
		assertError(t, s.do(t, http.MethodGet, "/nope", "", nil), http.StatusNotFound,
			`{"errorCode":"E011006","errorDescription":"Request endpoint not found","errorMessage":"The path /nope is invalid or doesn't support GET requests"}`)
	})

	t.Run("wrong method is a 404, not a 405", func(t *testing.T) {
		assertError(t, s.do(t, http.MethodGet, checkPath, "", nil), http.StatusNotFound,
			`{"errorCode":"E011006","errorDescription":"Request endpoint not found","errorMessage":"The path /v1/mgmt/fga/check is invalid or doesn't support GET requests"}`)
	})
}

// Invalid requests are rejected before they reach the cache or Descope
func TestContractValidation(t *testing.T) {
	descope := newFakeDescope(t)
	s := startServer(t, descope)

	const (
		relationsPath = "/v1/mgmt/fga/relations"
		deletePath    = "/v1/mgmt/fga/relations/delete"
		whoPath       = "/v1/mgmt/authz/re/who"
		targetAllPath = "/v1/mgmt/authz/re/targetall"
	)
	// tuple returns a request with one valid tuple, except for the given field: "" removes it
	tuple := func(field, value string) string {
		fields := map[string]string{"resource": "r1", "resourceType": "doc", "relation": "owner", "target": "u1", "targetType": "user"}
		fields[field] = value
		if value == "" {
			delete(fields, field)
		}
		b, err := json.Marshal(map[string]any{"tuples": []any{fields}}) //nolint:forbidigo // no backend helpers here
		require.NoError(t, err)
		return string(b)
	}
	long := func(n int) string { return strings.Repeat("a", n) }

	type testCase struct{ path, request, message string }
	tests := []testCase{
		{schemaPath, `{}`, "The dsl field is required"},
		{schemaPath, `{"dsl":"` + long(100_001) + `"}`, "The dsl field must be at most 100000 characters"},
		{whoPath, `{}`, "The resource field is required"},
		{whoPath, `{"resource":"r1"}`, "The relationDefinition field is required"},
		{whoPath, `{"resource":"r1","relationDefinition":"owner"}`, "The namespace field is required"},
		{targetAllPath, `{}`, "The target field is required"},
		{targetAllPath, `{"target":"` + long(1001) + `"}`, "The target field must be at most 1000 characters"},
	}
	for _, path := range []string{checkPath, relationsPath, deletePath} {
		for field, limit := range map[string]int{"resource": 1000, "resourceType": 100, "relation": 100, "target": 1000, "targetType": 100} {
			if field != "targetType" { // the only optional one
				tests = append(tests, testCase{path, tuple(field, ""), "The tuples[0]." + field + " field is required"})
			}
			tests = append(tests, testCase{path, tuple(field, long(limit+1)), fmt.Sprintf("The tuples[0].%s field must be at most %d characters", field, limit)})
		}
	}
	for _, tt := range tests {
		t.Run(tt.path+" "+tt.message, func(t *testing.T) {
			res := s.post(t, tt.path, "Pinvalid", tt.request)
			assert.Equal(t, http.StatusBadRequest, res.status)
			assert.JSONEq(t, fmt.Sprintf(`{"errorCode":"E011003","errorDescription":"Request is invalid","errorMessage":%q,"message":%[1]q}`, tt.message), res.body)
		})
	}
	assert.False(t, descope.received("Pinvalid"), "an invalid request reached Descope")

	t.Run("the target type is optional", func(t *testing.T) {
		assert.Equal(t, http.StatusOK, s.post(t, relationsPath, "Pvalid", tuple("targetType", "")).status)
	})
}

// A repeated lookup is answered from the cache, after its candidates are checked again. That check needs the
// request's context, or conditional access is decided without it.
func TestContractCachedLookups(t *testing.T) {
	descope := newFakeDescope(t)
	s := startServer(t, descope)

	tests := []struct {
		name            string
		path            string
		request         string
		descopeResponse string
		checkedTuple    string
	}{
		{
			name:            "WhoCanAccess",
			path:            "/v1/mgmt/authz/re/who",
			request:         `{"resource":"r1","relationDefinition":"owner","namespace":"doc","context":{"ip":"10.0.0.1"}}`,
			descopeResponse: `{"targets":["u1"]}`,
			checkedTuple:    `{"resource":"r1","resourceType":"doc","relation":"owner","target":"u1","targetType":"*"}`,
		},
		{
			name:            "WhatCanTargetAccess",
			path:            "/v1/mgmt/authz/re/targetall",
			request:         `{"target":"u1","context":{"ip":"10.0.0.1"}}`,
			descopeResponse: `{"relations":[{"resource":"r1","relationDefinition":"owner","namespace":"doc","target":"u1"}]}`,
			checkedTuple:    `{"resource":"r1","resourceType":"doc","relation":"owner","target":"u1","targetType":"*"}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			projectID := "P" + tt.name
			descope.handle(tt.path, respond(http.StatusOK, tt.descopeResponse))
			descope.handle(checkPath, respond(http.StatusOK, `{"tuples":[{"tuple":`+tt.checkedTuple+`,"allowed":true,"info":{"direct":true}}]}`))

			first := s.post(t, tt.path, projectID, tt.request)
			require.Equal(t, http.StatusOK, first.status, first.body)

			second := s.post(t, tt.path, projectID, tt.request)
			assert.JSONEq(t, first.body, second.body)
			assert.JSONEq(t, `{"ip":"10.0.0.1"}`, sentContext(t, descope.lastRequest(t, checkPath, projectID)))
		})
	}
}

// sentContext returns the context field of a request that authzcache sent to Descope
func sentContext(t *testing.T, r descopeRequest) string {
	var body struct{ Context json.RawMessage }
	require.NoError(t, json.NewDecoder(strings.NewReader(r.body)).Decode(&body))
	return string(body.Context)
}

// authzcache doesn't check the caller's key, so it must not be reachable from the network unless asked to
func TestContractBindAddress(t *testing.T) {
	var networkIP string
	addrs, err := net.InterfaceAddrs()
	require.NoError(t, err)
	for _, addr := range addrs {
		if ip, ok := addr.(*net.IPNet); ok && ip.IP.To4() != nil && ip.IP.IsGlobalUnicast() {
			networkIP = ip.IP.String()
			break
		}
	}
	if networkIP == "" {
		t.Skip("this machine has no network address")
	}

	descope := newFakeDescope(t)
	dial := func(s *testServer) error {
		conn, err := net.DialTimeout("tcp", net.JoinHostPort(networkIP, s.url[strings.LastIndex(s.url, ":")+1:]), 2*time.Second)
		if err == nil {
			_ = conn.Close()
		}
		return err
	}
	assert.Error(t, dial(startServer(t, descope)), "reachable from the network by default")
	assert.NoError(t, dial(startServer(t, descope, "HTTP_HOST=0.0.0.0")))
}

// The integration environment serves authzcache over TLS, with these env vars
func TestContractTLS(t *testing.T) {
	certFile, keyFile := selfSignedCert(t)
	s := startServer(t, newFakeDescope(t),
		"GRPC_GATEWAY_TLS_SERVER_ENABLED=true", "GRPC_GATEWAY_TLS_CLIENT_ENABLED=true",
		"GRPC_GATEWAY_TLS_SERVER_CERT_FILE="+certFile, "GRPC_GATEWAY_TLS_SERVER_KEY_FILE="+keyFile,
		"GRPC_TLS_SERVER_ENABLED=true", "GRPC_TLS_CLIENT_ENABLED=true", "GRPC_TLS_CA_CERT_FILE="+certFile,
		"GRPC_TLS_SERVER_CERT_FILE="+certFile, "GRPC_TLS_SERVER_KEY_FILE="+keyFile,
		"GRPC_TLS_CLIENT_CERT_FILE="+certFile, "GRPC_TLS_CLIENT_KEY_FILE="+keyFile,
	)

	res := s.post(t, checkPath, "Ptls", `{}`)
	assert.Equal(t, http.StatusOK, res.status, res.body)
	assert.NoError(t, serverCommand(t.Context(), s.env, "--healthz").Run())

	// the configured certificate is served, and is valid for the server's address
	certPEM, err := os.ReadFile(certFile) // #nosec G304 -- created by this test
	require.NoError(t, err)
	trusted := x509.NewCertPool()
	require.True(t, trusted.AppendCertsFromPEM(certPEM))
	conn, err := tls.Dial("tcp", strings.TrimPrefix(s.url, "https://"), &tls.Config{RootCAs: trusted, MinVersion: tls.VersionTLS12})
	require.NoError(t, err)
	_ = conn.Close()

	// plain HTTP is refused
	plain, err := http.Get(strings.Replace(s.url, "https", "http", 1) + "/livez")
	require.NoError(t, err)
	_ = plain.Body.Close()
	assert.Equal(t, http.StatusBadRequest, plain.StatusCode)
}

func selfSignedCert(t *testing.T) (certFile, keyFile string) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
	}
	cert, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	require.NoError(t, err)
	keyBytes, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)

	dir := t.TempDir()
	certFile, keyFile = filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	require.NoError(t, os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert}), 0o600))
	require.NoError(t, os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyBytes}), 0o600))
	return certFile, keyFile
}

// The connection is closed without a response when Descope is slower than the configured timeout
func TestContractWriteTimeout(t *testing.T) {
	descope := newFakeDescope(t)
	descope.handle(schemaPath, func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Second)
		respond(http.StatusOK, `{}`)(w, r)
	})
	s := startServer(t, descope, "AUTHZCACHE_HTTP_WRITE_TIMEOUT_IN_SECONDS=1")

	res, err := http.Post(s.url+schemaPath, "application/json", strings.NewReader(`{"dsl":"x"}`))
	if err == nil {
		_ = res.Body.Close()
	}
	assert.Error(t, err)
}

// The project ID decides whose cache is read, so it must come from the bearer token and nowhere else
func TestContractProjectID(t *testing.T) {
	descope := newFakeDescope(t)
	s := startServer(t, descope)

	// adds the headers that the server uses internally to pass the project ID along, and similar ones
	spoofed := func(header map[string]string) map[string]string {
		for _, name := range []string{"Project-Id", "x-descope-project-id", "PRID"} {
			header[name] = "Pevil"
			header["Grpc-Metadata-"+name] = "Pevil"
		}
		return header
	}

	tests := []struct {
		name      string
		header    map[string]string
		projectID string
	}{
		{"project ID and key", map[string]string{"Authorization": "Bearer Pone:key"}, "Pone"},
		{"project ID only", map[string]string{"Authorization": "Bearer Ptwo"}, "Ptwo"},
		{"project ID with a dot", map[string]string{"Authorization": "Bearer P.one:key"}, "P.one"},
		{"no authorization header", nil, "unknown"},
		{"not a bearer token", map[string]string{"Authorization": "Basic Pbasic"}, "unknown"},
		{"a header can't override the token", spoofed(map[string]string{"Authorization": "Bearer Pthree:key"}), "Pthree"},
		{"a header can't stand in for the token", spoofed(map[string]string{}), "unknown"},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dsl := fmt.Sprintf(`{"dsl":"case %d"}`, i) // unique, to match the request this case caused
			res := s.do(t, http.MethodPost, schemaPath, dsl, tt.header)
			require.Equal(t, http.StatusOK, res.status, res.body)
			assert.JSONEq(t, dsl, descope.lastRequest(t, schemaPath, tt.projectID).body)
		})
	}
}

// Kubernetes probes and the image's HEALTHCHECK depend on these
func TestContractHealth(t *testing.T) {
	s := startServer(t, newFakeDescope(t))

	for path, body := range map[string]string{
		"/livez":   `{"message":"OK"}`,
		"/readyz":  `{"status":{"draining":"false","gitSha":"test-git-sha","metrices":"UP","server":"UP","service":"UP","state":"OK"}}`,
		"/healthz": `{"message":"{\"gitSha\":\"test-git-sha\",\"metrices\":\"UP\",\"server\":\"UP\",\"service\":\"UP\",\"state\":\"OK\"}"}`,
	} {
		t.Run(path, func(t *testing.T) {
			res := s.do(t, http.MethodGet, path, "", nil)
			assert.Equal(t, http.StatusOK, res.status)
			assert.JSONEq(t, body, res.body)
		})
	}

	t.Run("--healthz succeeds while the server is up", func(t *testing.T) {
		assert.NoError(t, serverCommand(t.Context(), s.env, "--healthz").Run())
	})
	t.Run("--healthz fails when nothing is listening", func(t *testing.T) {
		env := append(s.env, "HTTP_PORT="+freePort(t)) // the last value of a repeated env var wins
		var exitErr *exec.ExitError
		require.ErrorAs(t, serverCommand(t.Context(), env, "--healthz").Run(), &exitErr)
		assert.Equal(t, 1, exitErr.ExitCode())
	})
}

// Log queries and dashboards select on these field names
func TestContractLogs(t *testing.T) {
	descope := newFakeDescope(t)
	s := startServer(t, descope)

	assertCommonFields := func(t *testing.T, entry map[string]any) {
		assert.Equal(t, "authzcacheservice", entry["SID"])
		assert.Equal(t, "contract", entry["APP_ENV"])
		assert.NotEmpty(t, entry["SUID"])
		_, err := time.Parse(time.RFC3339Nano, fmt.Sprint(entry["time"]))
		assert.NoError(t, err)
	}

	t.Run("startup reports the version", func(t *testing.T) {
		assertCommonFields(t, s.findLog(t, map[string]any{"level": "info", "message": "Starting authzcache", "git_sha": testGitSha}))
	})

	t.Run("request", func(t *testing.T) {
		s.post(t, checkPath, "Plogs", `{}`)
		entry := s.findLog(t, map[string]any{"level": "info", "message": "Checking authz", "MTD": "AuthzCache/Check", "PRID": "Plogs"})
		assertCommonFields(t, entry)
		assert.NotEmpty(t, entry["RID"])
	})

	t.Run("a Cloudflare ray becomes the request ID", func(t *testing.T) {
		const ray = "0123456789abcdef-TLV"
		s.do(t, http.MethodPost, checkPath, `{}`, map[string]string{"Authorization": "Bearer Pray:key", "Cf-Ray": ray})
		assert.Equal(t, ray, s.findLog(t, map[string]any{"message": "Checking authz", "PRID": "Pray"})["RID"])
	})

	t.Run("callers can't choose the request ID", func(t *testing.T) {
		s.do(t, http.MethodPost, checkPath, `{}`, map[string]string{
			"Authorization":     "Bearer Prid:key",
			"Cf-Ray":            "not a ray",
			"Grpc-Metadata-RID": "chosen",
			"RID":               "chosen",
		})
		rid := s.findLog(t, map[string]any{"message": "Checking authz", "PRID": "Prid"})["RID"]
		assert.NotEmpty(t, rid)
		assert.NotContains(t, []any{"chosen", "not a ray"}, rid)
	})

	t.Run("an error from Descope", func(t *testing.T) {
		descope.handle(schemaPath, respond(http.StatusBadRequest, `{"errorCode":"E011001","errorDescription":"Request is invalid","errorMessage":"bad dsl"}`))
		s.post(t, schemaPath, "Plogs", `{"dsl":"x"}`)
		assertCommonFields(t, s.findLog(t, map[string]any{
			"level":   "warn",
			"message": "bad dsl",
			"MTD":     "AuthzCache/CreateFGASchema",
			"PRID":    "Plogs",
			"error":   "[E171001] Request is invalid: bad dsl",
			"cause":   "[E011001] Request is invalid: bad dsl [Status-Code:400]",
		}))
	})

	t.Run("a request the gateway rejects", func(t *testing.T) {
		s.do(t, http.MethodGet, "/logs-nope", "", nil)
		entry := s.findLog(t, map[string]any{"level": "warn", "method": "GET", "path": "/logs-nope", "internal_error": false})
		assertCommonFields(t, entry)
		assert.NotEmpty(t, entry["RID"])
		assert.NotEmpty(t, entry["error"])
	})
}

// A caller that gives up must not cancel a write that already started, or the cache could miss a change Descope saved
func TestContractWriteSurvivesClientDisconnect(t *testing.T) {
	descope := newFakeDescope(t)
	started := make(chan struct{})
	canceled := make(chan bool, 1)
	descope.handle(schemaPath, func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-r.Context().Done(): // authzcache dropped its call to Descope
			canceled <- true
		case <-time.After(time.Second): // long enough for a cancellation to arrive
			canceled <- false
		}
		respond(http.StatusOK, `{}`)(w, r)
	})
	s := startServer(t, descope)

	ctx, disconnect := context.WithCancel(t.Context())
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url+schemaPath, strings.NewReader(`{"dsl":"x"}`))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer Pdisconnect:key")
	go func() {
		<-started
		disconnect()
	}()
	res, err := http.DefaultClient.Do(req)
	if err == nil {
		_ = res.Body.Close()
	}
	require.ErrorIs(t, err, context.Canceled)

	assert.False(t, <-canceled, "the call to Descope was canceled")
}

func TestContractShutdown(t *testing.T) {
	descope := newFakeDescope(t)
	started, release := make(chan struct{}), make(chan struct{})
	descope.handle(schemaPath, func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-release:
		case <-r.Context().Done(): // the server was killed by a failed test, don't block the cleanup
		}
		respond(http.StatusOK, `{}`)(w, r)
	})
	s := startServer(t, descope, "GRACEFUL_SHUTDOWN_DRAIN_DELAY=2", "GRACEFUL_SHUTDOWN_DRAIN_TIMEOUT=10")

	inFlight := make(chan int, 1)
	go func() {
		req, _ := http.NewRequest(http.MethodPost, s.url+schemaPath, strings.NewReader(`{"dsl":"x"}`))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			inFlight <- 0
			return
		}
		_ = res.Body.Close()
		inFlight <- res.StatusCode
	}()
	select {
	case <-started:
	case status := <-inFlight:
		require.FailNowf(t, "request finished before reaching Descope", "status %d", status)
	case <-time.After(10 * time.Second):
		require.FailNow(t, "request did not reach Descope")
	}

	require.NoError(t, s.cmd.Process.Signal(syscall.SIGTERM))

	// readiness fails first, while the server keeps serving for the drain delay
	require.Eventually(t, func() bool {
		res, err := http.Get(s.url + "/readyz")
		if err != nil {
			return false
		}
		_ = res.Body.Close()
		return res.StatusCode == http.StatusServiceUnavailable
	}, 1500*time.Millisecond, 20*time.Millisecond, "readyz did not fail while draining")
	assert.Equal(t, http.StatusOK, s.do(t, http.MethodGet, "/livez", "", nil).status)
	assert.Equal(t, http.StatusOK, s.post(t, checkPath, "Pdrain", `{}`).status)

	// a request that outlives the delay still gets its response
	time.Sleep(2500 * time.Millisecond)
	close(release)
	assert.Equal(t, http.StatusOK, <-inFlight)
	assert.NoError(t, s.cmd.Wait(), "exit code after a graceful shutdown")
}
