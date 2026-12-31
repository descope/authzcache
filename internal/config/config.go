package config

import (
	"crypto/tls"
	"os"
	"strconv"

	"github.com/rs/zerolog"
)

const (
	ConfigKeyDirectRelationCacheSizePerProject   = "AUTHZCACHE_DIRECT_RELATION_CACHE_SIZE_PER_PROJECT"
	ConfigKeyIndirectRelationCacheSizePerProject = "AUTHZCACHE_INDIRECT_RELATION_CACHE_SIZE_PER_PROJECT"
	ConfigKeyRemotePollingIntervalInMillis       = "AUTHZCACHE_REMOTE_POLLING_INTERVAL_IN_MILLIS"
	ConfigKeyPurgeCooldownWindowInMinutes        = "AUTHZCACHE_PURGE_COOLDOWN_WINDOW_IN_MINUTES"
	ConfigKeyCELEvalTimeoutInMillis              = "AUTHZCACHE_CEL_EVAL_TIMEOUT_IN_MILLIS" // wall-clock backstop per condition eval, default 1000ms
	ConfigKeySDKDebugLog                         = "AUTHZCACHE_SDK_DEBUG_LOG"              // TRUE/FALSE, default is FALSE
	ConfigKeyGitSha                              = "GIT_SHA"                               // set by the Docker build
	ConfigKeyServiceName                         = "SERVICE_NAME"                          // SID log field, default is authzcache
	ConfigKeyServiceUID                          = "SERVICE_UID"                           // SUID log field, default is the hostname
	ConfigKeyEnvironment                         = "APP_ENV"                               // APP_ENV log field, default is local
	ConfigKeyLogLevel                            = "LOG_LEVEL"                             // zerolog level number, default is 0 (debug)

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

	// HTTP server configuration. The TLS names are kept from when a gRPC gateway served the API.
	ConfigKeyHTTPPort                     = "HTTP_PORT"                                // default is 8189
	ConfigKeyHTTPHost                     = "HTTP_HOST"                                // default is 127.0.0.1, reachable only from the same host
	ConfigKeyHTTPWriteTimeout             = "HTTP_GATEWAY_WRITE_TIMEOUT"               // #nosec G101 -- not a credential; used when the authzcache specific timeout is not set
	ConfigKeyHTTPReadTimeout              = "HTTP_GATEWAY_READ_TIMEOUT"                // seconds, default is 10
	ConfigKeyHTTPReadHeaderTimeout        = "HTTP_GATEWAY_READ_HEADER_TIMEOUT"         // seconds, default is 10
	ConfigKeyHTTPIdleTimeout              = "HTTP_GATEWAY_IDLE_TIMEOUT"                // seconds, default is 30
	ConfigKeyTLSEnabled                   = "GRPC_GATEWAY_TLS_SERVER_ENABLED"          // TRUE/FALSE, default is FALSE
	ConfigKeyTLSCertFile                  = "GRPC_GATEWAY_TLS_SERVER_CERT_FILE"        // required with TLS
	ConfigKeyTLSKeyFile                   = "GRPC_GATEWAY_TLS_SERVER_KEY_FILE"         // required with TLS
	ConfigKeyTLSMinVersion                = "GRPC_GATEWAY_TLS_MIN_VERSION"             // 1.2 or 1.3, default is 1.2
	ConfigKeyGracefulShutdownDrainDelay   = "GRACEFUL_SHUTDOWN_DRAIN_DELAY"            // seconds to keep serving after SIGTERM while readyz fails, default is 0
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

func GetHTTPPort() string {
	return getString(ConfigKeyHTTPPort, "8189")
}

func GetHTTPReadTimeoutInSeconds() int {
	return getInt(ConfigKeyHTTPReadTimeout, 10)
}

func GetHTTPReadHeaderTimeoutInSeconds() int {
	return getInt(ConfigKeyHTTPReadHeaderTimeout, 10)
}

func GetHTTPIdleTimeoutInSeconds() int {
	return getInt(ConfigKeyHTTPIdleTimeout, 30)
}

func GetTLSEnabled() bool {
	return getBool(ConfigKeyTLSEnabled, false)
}

func GetTLSCertFile() string {
	return os.Getenv(ConfigKeyTLSCertFile)
}

func GetTLSKeyFile() string {
	return os.Getenv(ConfigKeyTLSKeyFile)
}

func GetTLSMinVersion() uint16 {
	if os.Getenv(ConfigKeyTLSMinVersion) == "1.3" {
		return tls.VersionTLS13
	}
	return tls.VersionTLS12
}

func GetGracefulShutdownDrainDelayInSeconds() int {
	return getInt(ConfigKeyGracefulShutdownDrainDelay, 0)
}

func GetGracefulShutdownDrainTimeoutInSeconds() int {
	return getInt(ConfigKeyGracefulShutdownDrainTimeout, 0)
}

func GetServiceName() string {
	return getString(ConfigKeyServiceName, "authzcache")
}

func GetServiceUID() string {
	hostname, _ := os.Hostname()
	return getString(ConfigKeyServiceUID, hostname)
}

func GetEnvironment() string {
	return getString(ConfigKeyEnvironment, "local")
}

func GetLogLevel() zerolog.Level {
	return zerolog.Level(getInt(ConfigKeyLogLevel, 0)) // #nosec G115 -- a level is a small number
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
