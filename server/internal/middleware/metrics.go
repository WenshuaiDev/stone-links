package middleware

import (
	"database/sql"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// Keys are registered RPC names and response codes. No free-form user data.
type metricKey struct {
	operation string
	code      int
}
type sample struct {
	count    int64
	duration time.Duration
}
type Metrics struct {
	mu                                    sync.Mutex
	totals                                map[metricKey]sample
	failures                              map[string]int64
	authTime                              time.Duration
	accepted, denied, limited, dependency int64
}

func (m *Metrics) Authentication(ok bool, elapsed time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.authTime += elapsed
	if ok {
		m.accepted++
	} else {
		m.denied++
	}
}
func (m *Metrics) request(op string, code int, d time.Duration, reason string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.totals == nil {
		m.totals = map[metricKey]sample{}
	}
	k := metricKey{op, code}
	v := m.totals[k]
	v.count++
	v.duration += d
	m.totals[k] = v
	if code >= 400 {
		if m.failures == nil {
			m.failures = make(map[string]int64)
		}
		switch reason {
		case "PREVIEW_STALE", "SCOPE_STALE", "SESSION_INVALID", "FORBIDDEN", "CSRF_REJECTED", "VERSION_EXHAUSTED", "VERSION_CONFLICT", "OUTCOME_UNKNOWN", "DEPENDENCY_UNAVAILABLE", "PROTECTED_OPERATION", "LAST_MAINTAINER":
			m.failures[reason]++
		default:
			m.failures["OTHER"]++
		}
	}
	if code == 429 {
		m.limited++
	}
	if code == 503 {
		m.dependency++
	}
}
func (m *Metrics) Write(w http.ResponseWriter, pool sql.DBStats, redisTotal, redisIdle uint32) {
	m.mu.Lock()
	defer m.mu.Unlock()
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	for reason, count := range m.failures {
		fmt.Fprintf(w, "stone_access_errors_total{reason=%q} %d\n", reason, count)
	}
	fmt.Fprintf(w, "stone_auth_seconds_sum %f\nstone_auth_seconds_count %d\n", m.authTime.Seconds(), m.accepted+m.denied)
	for k, v := range m.totals {
		fmt.Fprintf(w, "stone_requests_total{route=%q,status=\"%d\"} %d\n", k.operation, k.code, v.count)
		fmt.Fprintf(w, "stone_duration_seconds_sum{route=%q,status=\"%d\"} %f\n", k.operation, k.code, v.duration.Seconds())
	}
	fmt.Fprintf(w, "stone_auth_ok_total %d\nstone_auth_denied_total %d\nstone_limit_total %d\nstone_dependency_failures_total %d\n", m.accepted, m.denied, m.limited, m.dependency)
	fmt.Fprintf(w, "stone_db_open %d\nstone_db_busy %d\nstone_db_wait_total %d\nstone_redis_total %d\nstone_redis_idle %d\n", pool.OpenConnections, pool.InUse, pool.WaitCount, redisTotal, redisIdle)
}
