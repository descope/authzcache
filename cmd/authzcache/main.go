package main

import (
	"context"
	"net/http"
	"time"

	"github.com/descope/authzcache/internal/config"
	"github.com/descope/authzcache/internal/controllers"
	"github.com/descope/authzcache/internal/middlewares"
	"github.com/descope/authzcache/internal/services"
	"github.com/descope/authzcache/internal/services/caches"
	"github.com/descope/authzcache/internal/services/metrics"
	"github.com/descope/authzcache/internal/services/remote"
	se "github.com/descope/authzcache/pkg/authzcache/errors"
	authzcv1 "github.com/descope/authzcache/pkg/authzcache/proto/v1"
	cconfig "github.com/descope/backend/common/pkg/common/config"
	cctx "github.com/descope/backend/common/pkg/common/context"
	"github.com/descope/backend/common/pkg/common/grpc/httpgateway"
	"github.com/descope/backend/common/pkg/common/grpc/server"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/grpc"
)

const defaultServiceName = "authzcache"

func main() {
	serve()
}

func serve() {
	server.InitServiceName(defaultServiceName)

	collector := metrics.NewCollector()
	reporter := metrics.NewReporter(
		collector,
		remote.BaseURL(),
		remote.ManagementKey(),
		config.GetMetricsReportIntervalInSeconds(),
		config.GetMetricsReportEnabled(),
		config.GetMetricsLogsEnabled(),
	)

	ctx, err := server.StartServerWithGatewayAndOptions(
		[]server.RegisterGRPCFunc{
			func(ctx context.Context, s *grpc.Server) error {
				cctx.Logger(ctx).Info().
					Str("git_sha", cconfig.GetGitSha()).
					Msg("Starting authzcache")
				//authz cache service init
				as, err := services.New(ctx, caches.NewProjectAuthzCache, remote.NewDescopeClientWithProjectID, collector)
				if err != nil {
					cctx.Logger(ctx).Err(err).Msg("Failed creating authz cache")
					return err
				}
				cacheStats := func() map[string]caches.Stats { return as.CacheStats(ctx) }
				reporter.SetCacheStatsProvider(cacheStats)
				reporter.Start(ctx)
				if config.GetMetricsEndpointEnabled() {
					metrics.ServePrometheus(ctx, config.GetMetricsEndpointPort(), collector, cacheStats)
				}
				ctrl := controllers.New(as)
				authzcv1.RegisterAuthzCacheServer(s, ctrl)
				return nil
			},
		},
		[]server.RegisterHTTPFunc{
			func(ctx context.Context, mux *runtime.ServeMux, conn *grpc.ClientConn, srv *http.Server) error {
				setGatewayWriteTimeout(srv)
				return authzcv1.RegisterAuthzCacheHandler(ctx, mux, conn)
			},
		},
		server.ServerOptions{
			ServiceMiddlewares: []func(context.Context) func(h http.Handler) http.Handler{
				middlewares.ProjectIDParser,
			},
			HTTPGatewayServerOptions: []runtime.ServeMuxOption{
				runtime.WithErrorHandler(errorHandlerWithRetryAfter),
				runtime.WithIncomingHeaderMatcher(middlewares.ProjectIDHeaderMatcher),
			},
			SkipInitCommonProjectCache: true,
			SkipGatewayDialProxy:       true, // HTTPS_PROXY is for Descope calls only
		})

	if err != nil {
		cctx.Logger(ctx).Fatal().Str(config.MetricsKeyResourceServiceName, cconfig.GetServiceName()).Err(err).Msg("Failed to start server")
	}
}

// errorHandlerWithRetryAfter relays Descope's Retry-After onto the HTTP error response, the common handler drops grpc header metadata
func errorHandlerWithRetryAfter(ctx context.Context, mux *runtime.ServeMux, marshaler runtime.Marshaler, w http.ResponseWriter, r *http.Request, err error) {
	if md, ok := runtime.ServerMetadataFromContext(ctx); ok {
		if values := md.HeaderMD.Get(se.RetryAfterHeader); len(values) > 0 {
			w.Header().Set(se.RetryAfterHeader, values[0])
		}
	}
	httpgateway.HTTPErrorHandler(ctx, mux, marshaler, w, r, err)
}

// setGatewayWriteTimeout applies the configured gateway write timeout so a slow backend call returns via the cache instead of resetting the connection
func setGatewayWriteTimeout(srv *http.Server) {
	srv.WriteTimeout = time.Duration(config.GetGatewayWriteTimeoutInSeconds()) * time.Second
}
