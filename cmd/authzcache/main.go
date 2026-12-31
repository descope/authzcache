package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/descope/authzcache/internal/cctx"
	"github.com/descope/authzcache/internal/config"
	"github.com/descope/authzcache/internal/controllers"
	"github.com/descope/authzcache/internal/server"
	"github.com/descope/authzcache/internal/services"
	"github.com/descope/authzcache/internal/services/caches"
	"github.com/descope/authzcache/internal/services/metrics"
	"github.com/descope/authzcache/internal/services/remote"
	"github.com/rs/zerolog"
)

func main() {
	serve()
}

func serve() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx = zerolog.New(os.Stdout).Level(config.GetLogLevel()).With().Timestamp().Fields(map[string]any{
		"SID":     config.GetServiceName(),
		"SUID":    config.GetServiceUID(),
		"APP_ENV": config.GetEnvironment(),
	}).Logger().WithContext(ctx)

	// the image's HEALTHCHECK runs the binary with this flag
	if len(os.Args) > 1 && os.Args[1] == "--healthz" {
		if err := server.CheckHealth(); err != nil {
			cctx.Logger(ctx).Fatal().Err(err).Msg("Health check failed")
		}
		return
	}

	cctx.Logger(ctx).Info().Str("git_sha", config.GetGitSha()).Msg("Starting authzcache")
	collector := metrics.NewCollector()
	as, err := services.New(ctx, caches.NewProjectAuthzCache, remote.NewDescopeClientWithProjectID, collector)
	if err != nil {
		cctx.Logger(ctx).Fatal().Err(err).Msg("Failed creating authz cache")
	}
	cacheStats := func() map[string]caches.Stats { return as.CacheStats(ctx) }
	reporter := metrics.NewReporter(
		collector,
		remote.BaseURL(),
		remote.ManagementKey(),
		config.GetMetricsReportIntervalInSeconds(),
		config.GetMetricsReportEnabled(),
		config.GetMetricsLogsEnabled(),
	)
	reporter.SetCacheStatsProvider(cacheStats)
	reporter.Start(ctx)
	if config.GetMetricsEndpointEnabled() {
		metrics.ServePrometheus(ctx, config.GetMetricsEndpointPort(), collector, cacheStats)
	}

	if err := server.Run(ctx, controllers.New(as)); err != nil {
		cctx.Logger(ctx).Fatal().Err(err).Msg("Failed to start server")
	}
}
