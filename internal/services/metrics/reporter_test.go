package metrics

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/descope/authzcache/internal/services/caches"
	"github.com/descope/backend/common/pkg/common/utils"
	"github.com/descope/go-sdk/descope/api"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReporterPostsMetrics(t *testing.T) {
	var receivedBody metricsRequest
	var receivedAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/mgmt/fga/cache/metrics", r.URL.Path)
		require.Equal(t, http.MethodPost, r.Method)
		receivedAuth = r.Header.Get("Authorization")
		body, _ := io.ReadAll(r.Body)
		_ = utils.Unmarshal(body, &receivedBody)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	collector := NewCollector()
	collector.Record("proj1", APIWhoCanAccess, CallMetrics{CacheHit: true, CandidatesCount: 10, FilteredCount: 2, ResultSize: 8, DurationMs: 5})
	collector.Record("proj1", APIWhoCanAccess, CallMetrics{CacheHit: false, CandidatesCount: 0, FilteredCount: 0, ResultSize: 3, DurationMs: 30})

	reporter := NewReporter(collector, srv.URL, "mgmt-key", 1, true, false)
	called := 0
	reporter.SetCacheStatsProvider(func() map[string]caches.Stats {
		called++
		return map[string]caches.Stats{"proj1": {DirectEntries: 2}}
	})
	reporter.report(context.Background())
	require.Equal(t, 1, called, "sizes are read once per reporting window")

	require.Equal(t, "Bearer proj1:mgmt-key", receivedAuth)
	require.Len(t, receivedBody.Metrics, 1)
	m := receivedBody.Metrics[0]
	require.Equal(t, string(APIWhoCanAccess), m.API)
	require.Equal(t, int64(1), m.HitCount)
	require.Equal(t, int64(1), m.MissCount)
	require.Equal(t, int64(2), m.TotalCalls)
	require.InDelta(t, 10.0, float64(m.AvgHitCandidates), 0.01) // 10 candidates / 1 hit
	require.InDelta(t, 2.0, float64(m.AvgHitFiltered), 0.01)    // 2 filtered / 1 hit
	require.InDelta(t, 5.5, m.AvgResultSize, 0.01)
	require.Equal(t, int64(5), m.AvgDurationHitMs)
	require.Equal(t, int64(5), m.MinDurationHitMs)
	require.Equal(t, int64(5), m.MaxDurationHitMs)
	require.Equal(t, int64(30), m.AvgDurationMissMs)
	require.Equal(t, int64(30), m.MinDurationMissMs)
	require.Equal(t, int64(30), m.MaxDurationMissMs)
	require.Equal(t, int64(5), m.MinDurationMs)
	require.Equal(t, int64(30), m.MaxDurationMs)

	require.NotNil(t, receivedBody.Sizes)
	require.Equal(t, 2, receivedBody.Sizes.DirectEntries)
}

func TestReporterSendsSameClientUUIDOnEveryReport(t *testing.T) {
	var received []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received = append(received, r.Header.Get("x-descope-sdk-uuid"))
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	r := NewReporter(NewCollector(), srv.URL, "key", 60, true, false)
	// sizes alone are enough to trigger a post on each report
	r.SetCacheStatsProvider(func() map[string]caches.Stats {
		return map[string]caches.Stats{"proj1": {DirectEntries: 1}}
	})
	r.report(context.Background())
	r.report(context.Background())

	require.Len(t, received, 2)
	// the backend drops values that are not valid UUIDs
	require.NoError(t, uuid.Validate(received[0]))
	assert.Equal(t, received[0], received[1])
	// same ID the SDK sends when polling
	assert.Equal(t, api.InstanceUUID(), received[0])
}

func TestReporterPostsSizesForIdleProject(t *testing.T) {
	var receivedBody metricsRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = utils.Unmarshal(body, &receivedBody)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	reporter := NewReporter(NewCollector(), srv.URL, "key", 1, true, false)
	reporter.SetCacheStatsProvider(func() map[string]caches.Stats {
		return map[string]caches.Stats{"proj1": {IndirectEntries: 7}}
	})
	reporter.report(context.Background())

	require.Empty(t, receivedBody.Metrics)
	require.NotNil(t, receivedBody.Sizes)
	require.Equal(t, 7, receivedBody.Sizes.IndirectEntries)
}

func TestReporterSkipsEmptySizes(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		called = true
	}))
	defer srv.Close()

	reporter := NewReporter(NewCollector(), srv.URL, "key", 1, true, false)
	reporter.SetCacheStatsProvider(func() map[string]caches.Stats {
		return map[string]caches.Stats{"proj1": {}}
	})
	reporter.report(context.Background())

	require.False(t, called, "an idle project with nothing cached should not post")
}

func TestReporterDisabled(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		called = true
	}))
	defer srv.Close()

	collector := NewCollector()
	collector.Record("proj1", APIWhoCanAccess, CallMetrics{CacheHit: true, DurationMs: 1})

	reporter := NewReporter(collector, srv.URL, "key", 1, false, false)
	statsRead := false
	reporter.SetCacheStatsProvider(func() map[string]caches.Stats {
		statsRead = true
		return nil
	})
	reporter.report(context.Background())

	require.False(t, called, "disabled reporter should not post")
	require.True(t, statsRead, "sizes are read even when not posted")
	require.Empty(t, collector.SnapshotAndReset(), "window is drained even when not posted")
}

func TestReporterLogsOnly(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		called = true
	}))
	defer srv.Close()

	collector := NewCollector()
	collector.Record("proj1", APIWhoCanAccess, CallMetrics{CacheHit: true, DurationMs: 1})
	reporter := NewReporter(collector, srv.URL, "key", 1, false, true)
	reporter.SetCacheStatsProvider(func() map[string]caches.Stats {
		return map[string]caches.Stats{"proj1": {DirectEntries: 2}}
	})
	reporter.report(context.Background())

	require.False(t, called, "logs-only mode must not post")
}

func TestReporterLogsAndReportingDisabled(t *testing.T) {
	var called, statsRead atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		called.Store(true)
	}))
	defer srv.Close()

	collector := NewCollector()
	collector.Record("proj1", APIWhoCanAccess, CallMetrics{CacheHit: true, DurationMs: 1})
	reporter := NewReporter(collector, srv.URL, "key", 1, false, false)
	reporter.interval = 10 * time.Millisecond
	reporter.SetCacheStatsProvider(func() map[string]caches.Stats {
		statsRead.Store(true)
		return nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reporter.Start(ctx)
	time.Sleep(50 * time.Millisecond)

	require.False(t, called.Load(), "nothing is posted")
	require.False(t, statsRead.Load(), "the reporting loop does not run")
	require.NotEmpty(t, collector.SnapshotAndReset(), "the window is never drained")
}

func TestReporterHandlesHTTPError(t *testing.T) {
	callCount := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		callCount++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	collector := NewCollector()
	collector.Record("proj1", APIWhoCanAccess, CallMetrics{CacheHit: true, DurationMs: 1})

	reporter := NewReporter(collector, srv.URL, "key", 1, true, false)
	// should not panic on 500
	reporter.report(context.Background())
	require.Equal(t, 1, callCount)
}

func TestReporterComputesAverages(t *testing.T) {
	var receivedBody metricsRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = utils.Unmarshal(body, &receivedBody)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	collector := NewCollector()
	// 3 cache hits with durations 10, 20, 30; candidates 5, 10, 15; filtered 1, 2, 3; results 4, 8, 12
	for i, d := range []int64{10, 20, 30} {
		collector.Record("proj1", APIWhoCanAccess, CallMetrics{
			CacheHit:        true,
			CandidatesCount: (i + 1) * 5,
			FilteredCount:   (i + 1),
			ResultSize:      (i + 1) * 4,
			DurationMs:      d,
		})
	}

	reporter := NewReporter(collector, srv.URL, "key", 1, true, false)
	reporter.report(context.Background())

	require.Len(t, receivedBody.Metrics, 1)
	m := receivedBody.Metrics[0]
	require.Equal(t, int64(3), m.TotalCalls)
	require.Equal(t, int64(3), m.HitCount)
	require.Equal(t, int64(0), m.MissCount)
	require.InDelta(t, 10.0, m.AvgHitCandidates, 0.01) // (5+10+15)/3 hits
	require.InDelta(t, 2.0, m.AvgHitFiltered, 0.01)    // (1+2+3)/3 hits
	require.InDelta(t, 8.0, m.AvgResultSize, 0.01)     // (4+8+12)/3
	require.Equal(t, int64(20), m.AvgDurationHitMs)    // (10+20+30)/3
	require.Equal(t, int64(10), m.MinDurationHitMs)
	require.Equal(t, int64(30), m.MaxDurationHitMs)
	require.Equal(t, int64(20), m.AvgDurationMs)
	require.Equal(t, int64(10), m.MinDurationMs)
	require.Equal(t, int64(30), m.MaxDurationMs)
}

func TestReporterSkipsEmptySnapshot(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		called = true
	}))
	defer srv.Close()

	collector := NewCollector()
	reporter := NewReporter(collector, srv.URL, "key", 1, true, false)
	reporter.report(context.Background())

	require.False(t, called, "no metrics to report, should not post")
}

func TestBaseURLForProject(t *testing.T) {
	useURL := fmt.Sprintf("%s.use1.%s", defaultAPIPrefix, defaultDomainName)

	// No custom base URL — derive from project ID
	assert.EqualValues(t, defaultBaseURL, baseURLForProject("P2aAc4T2V93bddihGEx2Ryhc8e5Z", ""))
	assert.EqualValues(t, defaultBaseURL, baseURLForProject("", ""))
	assert.EqualValues(t, defaultBaseURL, baseURLForProject("Puse", ""))
	assert.EqualValues(t, defaultBaseURL, baseURLForProject("Puse1ar", ""))
	assert.EqualValues(t, useURL, baseURLForProject("Puse12aAc4T2V93bddihGEx2Ryhc8e5Zfoobar", ""))
	assert.EqualValues(t, useURL, baseURLForProject("Puse12aAc4T2V93bddihGEx2Ryhc8e5Z", ""))

	// Custom base URL always wins
	assert.EqualValues(t, "https://custom.example.com", baseURLForProject("Puse12aAc4T2V93bddihGEx2Ryhc8e5Z", "https://custom.example.com"))
	assert.EqualValues(t, "https://custom.example.com", baseURLForProject("", "https://custom.example.com"))
}
