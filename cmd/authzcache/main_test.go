package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/descope/authzcache/internal/config"
	se "github.com/descope/authzcache/pkg/authzcache/errors"
	cconfig "github.com/descope/backend/common/pkg/common/config"
	"github.com/descope/go-sdk/descope"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/metadata"
)

func TestGetGatewayWriteTimeoutInSeconds(t *testing.T) {
	t.Run("authzcache var applies", func(t *testing.T) {
		t.Setenv(config.ConfigKeyGatewayWriteTimeoutInSeconds, "40")
		assert.Equal(t, 40, config.GetGatewayWriteTimeoutInSeconds())
	})
	t.Run("raw HTTP_GATEWAY_WRITE_TIMEOUT applies when authzcache var unset", func(t *testing.T) {
		t.Setenv(cconfig.ConfigKeyHTTPWriteTimeout, "15")
		assert.Equal(t, 15, config.GetGatewayWriteTimeoutInSeconds())
	})
	t.Run("authzcache var wins over raw", func(t *testing.T) {
		t.Setenv(cconfig.ConfigKeyHTTPWriteTimeout, "15")
		t.Setenv(config.ConfigKeyGatewayWriteTimeoutInSeconds, "40")
		assert.Equal(t, 40, config.GetGatewayWriteTimeoutInSeconds())
	})
}

func TestErrorHandlerWithRetryAfter(t *testing.T) {
	handle := func(ctx context.Context) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/v1/check", nil)
		sdkErr := &descope.Error{
			Code:        "E170429",
			Description: "Rate limit exceeded for API endpoint",
			Info: map[string]any{
				descope.ErrorInfoKeys.HTTPResponseStatusCode:      http.StatusTooManyRequests,
				descope.ErrorInfoKeys.RateLimitExceededRetryAfter: 30,
			},
		}
		errorHandlerWithRetryAfter(ctx, runtime.NewServeMux(), &runtime.JSONPb{}, w, r, se.ServiceErrorFromSdkError(ctx, sdkErr))
		return w
	}

	t.Run("relays the header set by the grpc handler", func(t *testing.T) {
		md := runtime.ServerMetadata{HeaderMD: metadata.Pairs(se.RetryAfterHeader, "30")}
		res := handle(runtime.NewServerMetadataContext(context.Background(), md))
		assert.Equal(t, http.StatusTooManyRequests, res.Code)
		assert.Equal(t, "30", res.Header().Get(se.RetryAfterHeader))
	})
	t.Run("omits the header when the metadata is absent", func(t *testing.T) {
		res := handle(context.Background())
		assert.Equal(t, http.StatusTooManyRequests, res.Code)
		assert.Empty(t, res.Header().Get(se.RetryAfterHeader))
	})
}

func TestSetGatewayWriteTimeout(t *testing.T) {
	t.Run("applies the default", func(t *testing.T) {
		srv := &http.Server{ReadHeaderTimeout: time.Second}
		setGatewayWriteTimeout(srv)
		assert.Equal(t, time.Duration(config.GetGatewayWriteTimeoutInSeconds())*time.Second, srv.WriteTimeout)
	})
	t.Run("applies the configured override", func(t *testing.T) {
		t.Setenv(config.ConfigKeyGatewayWriteTimeoutInSeconds, "45")
		srv := &http.Server{ReadHeaderTimeout: time.Second}
		setGatewayWriteTimeout(srv)
		assert.Equal(t, 45*time.Second, srv.WriteTimeout)
	})
}

func TestServeStartsWithHTTPSProxy(t *testing.T) {
	const childEnv = "TEST_SERVE_CHILD"
	// child process: run the real server, the parent kills it when done
	if os.Getenv(childEnv) != "" {
		serve()
		return
	}

	// accepts connections but never answers, like a proxy that can't reach the container's own ports
	proxy, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = proxy.Close() })

	// net/http reads the proxy env once per process, so the server needs its own process
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestServeStartsWithHTTPSProxy$") // #nosec G204 G702 -- test binary
	cmd.Env = append(os.Environ(),
		childEnv+"=1",
		"HTTPS_PROXY=http://"+proxy.Addr().String(),
		"NO_PROXY=localhost,127.0.0.1", // the usual exclusions, they don't cover the gateway's host-less address
		cconfig.ConfigKeyPort+"=18190",
		cconfig.ConfigKeyHTTPPort+"=18189",
		config.ConfigKeyMetricsReportEnabled+"=FALSE",
	)
	require.NoError(t, cmd.Start())
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})

	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	require.Eventually(t, func() bool {
		res, err := client.Get("http://127.0.0.1:18189/livez")
		if err != nil {
			return false
		}
		_ = res.Body.Close()
		return res.StatusCode == http.StatusOK
	}, 15*time.Second, 100*time.Millisecond)
}
