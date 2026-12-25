package middleware

import (
	"context"
	"fmt"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/go-kratos/kratos/v2/log"
	"github.com/go-kratos/kratos/v2/middleware"
)

// Metrics belongs to one registry instance. No caller-supplied labels.
type Metrics struct {
	active                         atomic.Int64
	completed, failed, nanoseconds atomic.Uint64
}

func (m *Metrics) Chain(logger log.Logger, timeout time.Duration) []middleware.Middleware {
	return append([]middleware.Middleware{m.observe}, Chain(logger, timeout)...)
}

func (m *Metrics) observe(next middleware.Handler) middleware.Handler {
	return func(ctx context.Context, req any) (any, error) {
		start := time.Now()
		m.active.Add(1)
		defer m.active.Add(-1)
		reply, err := next(ctx, req)
		m.completed.Add(1)
		m.nanoseconds.Add(uint64(time.Since(start)))
		if err != nil {
			m.failed.Add(1)
		}
		return reply, err
	}
}

func (m *Metrics) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = fmt.Fprintf(w, `# TYPE registry_rpc_in_flight gauge
registry_rpc_in_flight %d
# TYPE registry_rpc_completed_total counter
registry_rpc_completed_total %d
# TYPE registry_rpc_failed_total counter
registry_rpc_failed_total %d
# TYPE registry_rpc_duration_seconds_total counter
registry_rpc_duration_seconds_total %.9f
`, m.active.Load(), m.completed.Load(), m.failed.Load(), float64(m.nanoseconds.Load())/float64(time.Second))
}
