// Package server serves the authzcache API over HTTP.
package server

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/descope/authzcache/internal/cctx"
	"github.com/descope/authzcache/internal/config"
	se "github.com/descope/authzcache/pkg/authzcache/errors"
	authzcv1 "github.com/descope/authzcache/pkg/authzcache/proto/v1"
	"github.com/google/uuid"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/protobuf/proto"
)

var (
	cfRayRegex          = regexp.MustCompile(`^[0-9a-f]{16}-[A-Z]{3}$`)
	nginxRequestIDRegex = regexp.MustCompile(`^[0-9a-f]{32}$`)
	projectIDRegex      = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
)

// Run serves the API until ctx ends, then lets the running requests finish
func Run(ctx context.Context, api authzcv1.AuthzCacheServer) error {
	var draining atomic.Bool
	handler, err := newHandler(ctx, api, &draining)
	if err != nil {
		return err // notest
	}
	srv := &http.Server{
		Addr:              config.GetHTTPHost() + ":" + config.GetHTTPPort(),
		Handler:           handler,
		ReadTimeout:       seconds(config.GetHTTPReadTimeoutInSeconds()),
		ReadHeaderTimeout: seconds(config.GetHTTPReadHeaderTimeoutInSeconds()),
		WriteTimeout:      seconds(config.GetGatewayWriteTimeoutInSeconds()),
		IdleTimeout:       seconds(config.GetHTTPIdleTimeoutInSeconds()),
		TLSConfig:         &tls.Config{MinVersion: config.GetTLSMinVersion()}, // #nosec G402 -- at least 1.2
		// requests that arrive during the shutdown delay must not start out canceled
		BaseContext: func(net.Listener) context.Context { return context.WithoutCancel(ctx) },
	}

	stopped := make(chan error, 1)
	go func() {
		cctx.Logger(ctx).Info().Str("address", srv.Addr).Bool("tls", config.GetTLSEnabled()).Msg("Serving HTTP")
		if config.GetTLSEnabled() {
			stopped <- srv.ListenAndServeTLS(config.GetTLSCertFile(), config.GetTLSKeyFile())
		} else {
			stopped <- srv.ListenAndServe()
		}
	}()
	select {
	case err := <-stopped:
		return err
	case <-ctx.Done():
	}

	// fail readiness first and keep serving, until the load balancers stop sending requests here
	draining.Store(true)
	cctx.Logger(ctx).Info().Msg("Shutting down")
	time.Sleep(seconds(config.GetGracefulShutdownDrainDelayInSeconds()))
	shutdown(context.WithoutCancel(ctx), srv)
	return nil
}

func shutdown(ctx context.Context, srv *http.Server) {
	if timeout := seconds(config.GetGracefulShutdownDrainTimeoutInSeconds()); timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	if err := srv.Shutdown(ctx); err != nil {
		cctx.Logger(ctx).Warn().Err(err).Msg("Running requests did not finish in time, closing their connections")
		_ = srv.Close()
	}
}

// CheckHealth calls the server that runs in the same container
func CheckHealth() error {
	scheme := "http"
	if config.GetTLSEnabled() {
		scheme = "https"
	}
	client := &http.Client{
		Timeout:   5 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: config.GetTLSMinVersion(), InsecureSkipVerify: true}}, // #nosec G402 -- only calls this container
	}
	res, err := client.Get(scheme + "://" + config.GetHTTPHost() + ":" + config.GetHTTPPort() + "/healthz")
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return se.UntypedError.New("health check returned " + res.Status)
	}
	return nil
}

func newHandler(ctx context.Context, api authzcv1.AuthzCacheServer, draining *atomic.Bool) (http.Handler, error) {
	mux := runtime.NewServeMux(
		runtime.WithErrorHandler(writeError),
		runtime.WithForwardResponseOption(func(_ context.Context, w http.ResponseWriter, _ proto.Message) error {
			setNoStore(w)
			return nil
		}),
	)
	health := map[string]func() (status int, body any){
		"/livez": func() (int, any) {
			return http.StatusOK, map[string]string{"message": "OK"}
		},
		"/healthz": func() (int, any) {
			state, _ := json.Marshal(healthState())
			return http.StatusOK, map[string]string{"message": string(state)}
		},
		"/readyz": func() (int, any) {
			state := healthState()
			state["draining"] = "false"
			status := http.StatusOK
			if draining.Load() {
				state["draining"] = "true"
				status = http.StatusServiceUnavailable
			}
			return status, map[string]any{"status": state}
		},
	}
	for path, check := range health {
		err := mux.HandlePath(http.MethodGet, path, func(w http.ResponseWriter, _ *http.Request, _ map[string]string) {
			status, body := check()
			setNoStore(w)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(body)
		})
		if err != nil {
			return nil, err // notest
		}
	}
	if err := authzcv1.RegisterAuthzCacheHandlerServer(ctx, mux, service{next: api}); err != nil {
		return nil, err // notest
	}
	return withRequestContext(mux), nil
}

// healthState has a fixed list of parts, which existing health checks expect: the server is healthy when it answers
func healthState() map[string]string {
	state := map[string]string{"state": "OK", "server": "UP", "service": "UP", "metrices": "UP"}
	if sha := config.GetGitSha(); sha != "" {
		state["gitSha"] = sha
	}
	return state
}

func setNoStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store, no-cache")
}

// withRequestContext sets the project ID and the log fields of the request
func withRequestContext(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rid := uuid.NewString()
		fields := map[string]any{}
		if ray := r.Header.Values("Cf-Ray"); len(ray) == 1 && cfRayRegex.MatchString(ray[0]) {
			rid = ray[0]
			fields["cf-ray"] = rid
		} else if id := r.Header.Values("X-Nginx-Request-ID"); len(id) == 1 && nginxRequestIDRegex.MatchString(id[0]) {
			rid = id[0]
		}
		fields["RID"] = rid
		ctx := cctx.WithLogFields(r.Context(), fields)
		ctx = cctx.AddProjectID(ctx, projectIDFromToken(r.Header.Get("Authorization")))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// projectIDFromToken reads "Bearer <project ID>[:<key>]". It decides whose cache is used, and nothing else may set it.
func projectIDFromToken(authorization string) string {
	parts := strings.Split(authorization, "Bearer ")
	if len(parts) != 2 {
		return ""
	}
	projectID, _, hasKey := strings.Cut(parts[1], ":")
	if !hasKey && len(projectID) >= 70 && projectID[0] == 'K' {
		return "" // an access key without a project ID, which must not reach the logs
	}
	if !projectIDRegex.MatchString(projectID) {
		return ""
	}
	return projectID
}

func seconds(n int) time.Duration {
	return time.Duration(n) * time.Second
}
