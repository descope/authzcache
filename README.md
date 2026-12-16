# Descope AuthZ Cache

A high-performance authorization cache service that accelerates Fine-Grained Authorization (FGA) checks by caching authorization data locally within your cluster.

## Docker Image

The latest image from the main branch is available on [Docker Hub](https://hub.docker.com/r/descope/authzcache).

## Quick Start

Run the service with Docker:

```bash
docker run -d \
  --name authzcache \
  -p 8189:8189 \
  -e HTTP_HOST=0.0.0.0 \
  -e DESCOPE_MANAGEMENT_KEY=your_management_key_here \
  descope/authzcache:latest
```

## Configuration

### Required Environment Variables

- `DESCOPE_MANAGEMENT_KEY` - Your Descope management key for authentication, required (and recommended) scope is "FGA read/write" permissions.

### Optional Environment Variables

- `DESCOPE_BASE_URL` - Custom Descope base URL (default: production Descope service)
- `CONTAINER_HTTP_PORT` - HTTP gateway port (default: 8189)
- `AUTHZCACHE_SDK_DEBUG_LOG` - Enable debug logging of the internally used Descope SDK (TRUE/FALSE, default: FALSE)
- `AUTHZCACHE_DIRECT_RELATION_CACHE_SIZE_PER_PROJECT` - Direct relation cache size per project (default: 1,000,000)
- `AUTHZCACHE_INDIRECT_RELATION_CACHE_SIZE_PER_PROJECT` - Indirect relation cache size per project (default: 1,000,000)
- `AUTHZCACHE_REMOTE_POLLING_INTERVAL_IN_MILLIS` - Remote polling interval in milliseconds (default: 15,000)
- `AUTHZCACHE_PURGE_COOLDOWN_WINDOW_IN_MINUTES` - Cooldown window in minutes before purging cache on refresh error (default: 0, meaning immediate purge). When set to a positive value, the cache will wait for the specified duration after the first error before purging. If a successful response is received during the cooldown window, the purge is cancelled. This provides a balance between data freshness and availability during temporary service disruptions. During this window, the cache continues serving stale and potentially invalid authorization data, which may not reflect current permissions.
- `AUTHZCACHE_LOOKUP_CACHE_ENABLED` - Enable the lookup cache for `WhoCanAccess`/`WhatCanTargetAccess` queries; cached candidates are always re-verified against the fresh check cache (TRUE/FALSE, default: TRUE)
- `AUTHZCACHE_LOOKUP_CACHE_SIZE_PER_PROJECT` - Max number of lookup cache entries per project (default: 10,000)
- `AUTHZCACHE_LOOKUP_CACHE_TTL_IN_SECONDS` - TTL in seconds for lookup cache entries (default: 60, minimum: 1)
- `AUTHZCACHE_LOOKUP_CACHE_MAX_RESULT_SIZE` - Skip caching lookup results larger than this size (default: 1,000)
- `AUTHZCACHE_METRICS_REPORT_ENABLED` - Periodically send cache metrics (hit/miss counts, latency, cache entry counts) to Descope (TRUE/FALSE, default: TRUE)
- `AUTHZCACHE_METRICS_LOGS_ENABLED` - Periodically write cache metrics (hit/miss counts, latency, cache entry counts) to the local container log (TRUE/FALSE, default: FALSE)
- `AUTHZCACHE_METRICS_ENDPOINT_ENABLED` - Serve cache metrics (hit/miss counts, latency, cache entry counts) in Prometheus format at `GET /metrics` on a separate port (TRUE/FALSE, default: FALSE)
- `AUTHZCACHE_METRICS_ENDPOINT_PORT` - Port of the Prometheus metrics endpoint (default: 9189)
- `AUTHZCACHE_METRICS_REPORT_INTERVAL_IN_SECONDS` - How often to report or log metrics, in seconds (default: 60, minimum: 10)
- `AUTHZCACHE_HTTP_WRITE_TIMEOUT_IN_SECONDS` - Max seconds the gateway will spend producing a response before it closes the connection and returns a "socket hang up" (default: 30). Takes precedence over the generic `HTTP_GATEWAY_WRITE_TIMEOUT`, which is still honored when this is unset.

### How the lookup cache uses TTL

The lookup caches for `WhoCanAccess` and `WhatCanTargetAccess` use their TTL differently from the check (relation) cache.

The check cache is kept fresh both by remote polling and by pass-through requests, so it tracks the current state of relations. A lookup result is re-verified against the check cache on every call, so an entry whose access has been removed is dropped from the result.

New entries, however, do not appear until the TTL expires. A relation granted after a lookup result was cached is not part of that cached result, so a `WhoCanAccess` / `WhatCanTargetAccess` call keeps omitting the newly authorized entry until the result's TTL (`AUTHZCACHE_LOOKUP_CACHE_TTL_IN_SECONDS`) expires and the result is refetched from the backend.

### Prometheus metrics

With `AUTHZCACHE_METRICS_ENDPOINT_ENABLED=TRUE`, the metrics are served at `GET /metrics` on `AUTHZCACHE_METRICS_ENDPOINT_PORT`, separate from the API port and bound to `HTTP_HOST` like the API (default `127.0.0.1`); set `HTTP_HOST=0.0.0.0` to scrape it from other pods. The endpoint has no authentication, so don't expose that port outside the cluster. Counters accumulate from startup.

| Metric | Type | Labels |
|---|---|---|
| `authzcache_calls_total` | counter | `project_id`, `api`, `result` (`hit`, `miss`) |
| `authzcache_call_duration_seconds` | histogram | `project_id`, `api`, `result` |
| `authzcache_cache_entries` | gauge | `project_id`, `cache` (`direct`, `indirect`, `lookup`) |

## Ports

- **8189** - HTTP REST API endpoint
- **9189** - Prometheus metrics endpoint, when `AUTHZCACHE_METRICS_ENDPOINT_ENABLED` is set

## Health Check

The service exposes health check endpoints for container orchestration, on the HTTP port (default: 8189):

- `GET /livez` - Liveness: the process is up and serving
- `GET /readyz` - Readiness: the server can receive traffic, returns 503 while draining (see below)
- `GET /healthz` - General health status

```bash
curl http://localhost:8189/livez
# {"message":"OK"}

curl http://localhost:8189/readyz
# {"status":{"draining":"false", "gitSha":"...", "metrices":"UP", "server":"UP", "service":"UP", "state":"OK"}}
```

Example Kubernetes probes:

```yaml
livenessProbe:
  httpGet:
    path: /livez
    port: 8189
readinessProbe:
  httpGet:
    path: /readyz
    port: 8189
```

To have `/readyz` return 503 before the server stops, set `GRACEFUL_SHUTDOWN_DRAIN_DELAY` to the number of seconds to keep serving after `SIGTERM` (default: 0, the server closes immediately). Keep it below the pod's `terminationGracePeriodSeconds`.

These endpoints don't verify connectivity to Descope or the management key. To validate those, run an FGA check through the cache after deploying.

## Using From Your Application (Go Example)

To have the Descope SDK use this cache container for accelerating FGA checks, pass its URL via the `FGACacheURL` configuration field when initializing your Descope SDK client. Point the URL to the running container/service inside your local environment or cluster.

For a locally run Docker container (as shown above) the URL will typically be `http://localhost:8189` (or the mapped host/port you selected). In Kubernetes or another orchestrator, use the internal service DNS name, e.g. `http://authzcache.default.svc.cluster.local:8189`.

Example code snippet:

```go
// Package declaration and imports would go here

  // Replace placeholders with your actual values.
  const (
    YourProjectID                     = "your-project-id"
    YourFGAReadWriteApprovedMGMTKey   = "your-management-key" // must have proper FGA permissions
    URLToThisContainer                = "http://localhost:8189" // or cluster service URL
  )

  // Initialize the Descope SDK client with the AuthZ cache URL.
  err := client.InitDescopeSDKClient(ctx, &azcf.DescopeSDKClientConfig{
    ProjectID:    YourProjectID,
    MgmtKey:      YourFGAReadWriteApprovedMGMTKey,
    FGACacheURL:  URLToThisContainer,
  })
  if err != nil {
    panic(err)
  }

  // Continue with your application logic...
}
```

Notes:

- Ensure the container is reachable from where your code runs (network policy / firewall / service mesh settings).
- The cache automatically syncs with remote authorization data based on the polling interval environment variable.

## License

This project is licensed under the MIT License - see the [LICENSE](LICENSE) file for details.

Alternatively, this project is also available under the Apache License 2.0 - see the [LICENSE-APACHE](LICENSE-APACHE) file for details.

You may choose either license for your use of this software.

## Support

For technical support and questions, please contact your Descope representative.
