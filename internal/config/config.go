package config

import (
	"os"
	"strconv"
)

const (
	ConfigKeyDirectRelationCacheSizePerProject   = "AUTHZCACHE_DIRECT_RELATION_CACHE_SIZE_PER_PROJECT"
	ConfigKeyIndirectRelationCacheSizePerProject = "AUTHZCACHE_INDIRECT_RELATION_CACHE_SIZE_PER_PROJECT"
	ConfigKeyRemotePollingIntervalInMillis       = "AUTHZCACHE_REMOTE_POLLING_INTERVAL_IN_MILLIS"
	ConfigKeyPurgeCooldownWindowInMinutes        = "AUTHZCACHE_PURGE_COOLDOWN_WINDOW_IN_MINUTES"
	ConfigKeyCELEvalTimeoutInMillis              = "AUTHZCACHE_CEL_EVAL_TIMEOUT_IN_MILLIS" // wall-clock backstop per condition eval, default 1000ms
	ConfigKeySDKDebugLog                         = "AUTHZCACHE_SDK_DEBUG_LOG"              // TRUE/FALSE, default is FALSE
	ConfigKeyGitSha                              = "GIT_SHA"                               // set by the Docker build
	MetricsKeyResourceServiceName                = "service_name"

	HeaderGitSha = "x-descope-authzcache-git-sha" // tells Descope which authzcache version is calling

	// Lookup cache configuration
	ConfigKeyLookupCacheEnabled        = "AUTHZCACHE_LOOKUP_CACHE_ENABLED"          // TRUE/FALSE, default is TRUE
	ConfigKeyLookupCacheSizePerProject = "AUTHZCACHE_LOOKUP_CACHE_SIZE_PER_PROJECT" // max entries per project
	ConfigKeyLookupCacheTTLInSeconds   = "AUTHZCACHE_LOOKUP_CACHE_TTL_IN_SECONDS"   // TTL for lookup cache entries
	ConfigKeyLookupCacheMaxResultSize  = "AUTHZCACHE_LOOKUP_CACHE_MAX_RESULT_SIZE"  // max result size to cache (skip caching large results)

	// Metrics reporting configuration
	ConfigKeyMetricsReportEnabled           = "AUTHZCACHE_METRICS_REPORT_ENABLED"             // TRUE/FALSE, default is TRUE
	ConfigKeyMetricsReportIntervalInSeconds = "AUTHZCACHE_METRICS_REPORT_INTERVAL_IN_SECONDS" // interval in seconds, default is 60, min is 10
	ConfigKeyMetricsLogsEnabled             = "AUTHZCACHE_METRICS_LOGS_ENABLED"               // TRUE/FALSE, default is FALSE
	ConfigKeyMetricsEndpointEnabled         = "AUTHZCACHE_METRICS_ENDPOINT_ENABLED"           // TRUE/FALSE, default is FALSE
	ConfigKeyMetricsEndpointPort            = "AUTHZCACHE_METRICS_ENDPOINT_PORT"              // default is 9189

	// HTTP gateway configuration
	ConfigKeyHTTPHost                     = "HTTP_HOST"                                // default is 127.0.0.1, reachable only from the same host
	ConfigKeyHTTPWriteTimeout             = "HTTP_GATEWAY_WRITE_TIMEOUT"               // #nosec G101 -- not a credential; used when the authzcache specific timeout is not set
	ConfigKeyGracefulShutdownDrainTimeout = "GRACEFUL_SHUTDOWN_DRAIN_TIMEOUT"          // max seconds to wait for running requests at shutdown, default is no limit
	ConfigKeyGatewayWriteTimeoutInSeconds = "AUTHZCACHE_HTTP_WRITE_TIMEOUT_IN_SECONDS" // gateway response-write timeout; default 30, the node-sdk cache-abort ceiling
)

func GetDirectRelationCacheSizePerProject() int {
	return getInt(ConfigKeyDirectRelationCacheSizePerProject, 1_000_000)
}

func GetIndirectRelationCacheSizePerProject() int {
	return getInt(ConfigKeyIndirectRelationCacheSizePerProject, 1_000_000)
}

func GetRemotePollingIntervalInMillis() int {
	return max(15_000, getInt(ConfigKeyRemotePollingIntervalInMillis, 15_000))
}

func GetCELEvalTimeoutInMillis() int {
	return max(1, getInt(ConfigKeyCELEvalTimeoutInMillis, 1000))
}

func GetSDKDebugLog() bool {
	return getBool(ConfigKeySDKDebugLog, false)
}

func GetPurgeCooldownWindowInMinutes() int {
	return max(0, getInt(ConfigKeyPurgeCooldownWindowInMinutes, 0))
}

func GetLookupCacheEnabled() bool {
	return getBool(ConfigKeyLookupCacheEnabled, true)
}

func GetLookupCacheSizePerProject() int {
	return getInt(ConfigKeyLookupCacheSizePerProject, 10_000)
}

func GetLookupCacheTTLInSeconds() int {
	return max(1, getInt(ConfigKeyLookupCacheTTLInSeconds, 60))
}

func GetLookupCacheMaxResultSize() int {
	return getInt(ConfigKeyLookupCacheMaxResultSize, 1000)
}

func GetMetricsReportEnabled() bool {
	return getBool(ConfigKeyMetricsReportEnabled, true)
}

func GetMetricsLogsEnabled() bool {
	return getBool(ConfigKeyMetricsLogsEnabled, false)
}

func GetMetricsEndpointEnabled() bool {
	return getBool(ConfigKeyMetricsEndpointEnabled, false)
}

func GetMetricsEndpointPort() int {
	return getInt(ConfigKeyMetricsEndpointPort, 9189)
}

func GetMetricsReportIntervalInSeconds() int {
	return max(10, getInt(ConfigKeyMetricsReportIntervalInSeconds, 60))
}

func GetGatewayWriteTimeoutInSeconds() int {
	// AUTHZCACHE override wins; else the shared HTTP_GATEWAY_WRITE_TIMEOUT; else 30 (the node-sdk cache-abort ceiling)
	if v := getInt(ConfigKeyGatewayWriteTimeoutInSeconds, 0); v > 0 {
		return v
	}
	if v := getInt(ConfigKeyHTTPWriteTimeout, 0); v > 0 {
		return v
	}
	return 30
}

func GetHTTPHost() string {
	return getString(ConfigKeyHTTPHost, "127.0.0.1")
}

func GetGracefulShutdownDrainTimeoutInSeconds() int {
	return getInt(ConfigKeyGracefulShutdownDrainTimeout, 0)
}

func GetGitSha() string {
	return os.Getenv(ConfigKeyGitSha)
}

func getString(key, defaultValue string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return defaultValue
}

// getInt returns the default for a missing or invalid value
func getInt(key string, defaultValue int) int {
	if v, err := strconv.Atoi(os.Getenv(key)); err == nil {
		return v
	}
	return defaultValue
}

// getBool returns the default for a missing or invalid value
func getBool(key string, defaultValue bool) bool {
	if v, err := strconv.ParseBool(os.Getenv(key)); err == nil {
		return v
	}
	return defaultValue
}
