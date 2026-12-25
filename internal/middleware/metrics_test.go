package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v2/middleware"
	"google.golang.org/grpc/metadata"
)

func TestMetricsAndCorrelation(t *testing.T) {
	logger := new(captureLogger)
	m := new(Metrics)
	h := middleware.Chain(m.Chain(logger, time.Second)...)(func(_ context.Context, req any) (any, error) {
		if m.active.Load() != 1 {
			t.Fatal("missing active request")
		}
		if req == nil {
			panic("test")
		}
		return nil, nil
	})
	id := strings.Repeat("ab", 16)
	for _, value := range []string{id, strings.Repeat("z", 32)} {
		ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-job-id", value))
		if _, err := h(ctx, "private payload"); err != nil {
			t.Fatal(err)
		}
	}
	entries := logger.snapshot()
	if entries[0]["job_id"] != id || entries[1]["job_id"] != nil {
		t.Fatal("job ID validation failed")
	}
	if _, err := h(t.Context(), nil); err == nil {
		t.Fatal("panic should be recovered")
	}
	w := httptest.NewRecorder()
	m.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	output := w.Body.String()
	for _, line := range []string{"registry_rpc_in_flight 0", "registry_rpc_completed_total 3", "registry_rpc_failed_total 1"} {
		if !strings.Contains(output, line+"\n") {
			t.Fatalf("missing %q in %s", line, output)
		}
	}
	if strings.Contains(output, id) || strings.Contains(output, "private") {
		t.Fatal("metrics exposed request data")
	}
}
