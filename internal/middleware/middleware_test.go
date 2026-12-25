package middleware

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	kerrors "github.com/go-kratos/kratos/v2/errors"
	"github.com/go-kratos/kratos/v2/log"
	"github.com/go-kratos/kratos/v2/middleware"
	"github.com/go-kratos/kratos/v2/transport"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type captureLogger struct {
	mu      sync.Mutex
	entries []map[string]any
}

func (c *captureLogger) Log(level log.Level, keyvals ...any) error {
	m := map[string]any{"level": level.String()}
	for i := 0; i+1 < len(keyvals); i += 2 {
		k := fmt.Sprint(keyvals[i])
		m[k] = keyvals[i+1]
	}
	c.mu.Lock()
	c.entries = append(c.entries, m)
	c.mu.Unlock()
	return nil
}

func (c *captureLogger) snapshot() []map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]map[string]any, len(c.entries))
	copy(out, c.entries)
	return out
}

type fakeTransport struct {
	op string
}

func (f fakeTransport) Kind() transport.Kind            { return transport.KindGRPC }
func (f fakeTransport) Endpoint() string                { return "" }
func (f fakeTransport) Operation() string               { return f.op }
func (f fakeTransport) RequestHeader() transport.Header { return nil }
func (f fakeTransport) ReplyHeader() transport.Header   { return nil }

func TestRecoverySanitizesPanicAndNeverLogsRequest(t *testing.T) {
	cl := &captureLogger{}
	mw := Recovery(cl)
	h := mw(func(ctx context.Context, req any) (any, error) {
		panic("boom")
	})

	ctx := transport.NewServerContext(context.Background(), fakeTransport{op: "/agents.v1.AgentRegistry/CreateAgent"})
	secret := "TOP_SECRET_SYSTEM_PROMPT_VALUE"
	reply, err := h(ctx, map[string]string{"system_prompt": secret})
	if reply != nil {
		t.Fatalf("expected nil reply, got %v", reply)
	}
	ke := kerrors.FromError(err)
	if ke.Code != 500 || ke.Reason != ReasonInternalError {
		t.Fatalf("unexpected error: %+v", ke)
	}
	if strings.Contains(ke.Message, "boom") || strings.Contains(ke.Message, "goroutine") {
		t.Fatalf("error message leaked internals: %q", ke.Message)
	}

	entries := cl.snapshot()
	if len(entries) != 1 {
		t.Fatalf("expected 1 log entry, got %d", len(entries))
	}
	logged := fmt.Sprint(entries[0])
	if strings.Contains(logged, secret) {
		t.Fatalf("log leaked request payload: %s", logged)
	}
	if entries[0]["operation"] != "/agents.v1.AgentRegistry/CreateAgent" {
		t.Fatalf("unexpected operation: %v", entries[0]["operation"])
	}
}

func TestTimeoutAppliesAndPreservesShorterDeadline(t *testing.T) {
	mw := Timeout(500 * time.Millisecond)

	// Without caller deadline, middleware sets one (~500ms).
	var got time.Duration
	h := mw(func(ctx context.Context, req any) (any, error) {
		dl, ok := ctx.Deadline()
		if !ok {
			t.Fatal("expected deadline on context")
		}
		got = time.Until(dl)
		return "ok", nil
	})
	if _, err := h(context.Background(), nil); err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if got <= 0 || got > 550*time.Millisecond {
		t.Fatalf("unexpected timeout remaining: %v", got)
	}

	// Shorter caller deadline must be preserved.
	shortCtx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := h(shortCtx, nil); err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if got > 60*time.Millisecond {
		t.Fatalf("shorter caller deadline was overwritten: %v", got)
	}

	// Non-positive timeout is a no-op.
	noop := Timeout(0)(func(ctx context.Context, req any) (any, error) {
		if _, ok := ctx.Deadline(); ok {
			t.Fatal("expected no deadline for Timeout(0)")
		}
		return "ok", nil
	})
	if _, err := noop(context.Background(), nil); err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
}

func TestLoggingOmitsPayloadsAndClassifiesErrors(t *testing.T) {
	cl := &captureLogger{}
	secret := "NEVER_LOG_THIS_PROMPT"

	tests := []struct {
		name       string
		err        error
		wantCode   string
		wantReason string
	}{
		{name: "ok", err: nil, wantCode: "OK", wantReason: ""},
		{name: "kratos", err: kerrors.NotFound("AGENT_NOT_FOUND", "missing"), wantCode: "404", wantReason: "AGENT_NOT_FOUND"},
		{name: "grpc", err: status.Error(codes.Aborted, "stale"), wantCode: "Aborted", wantReason: ""},
		{name: "deadline", err: context.DeadlineExceeded, wantCode: "DeadlineExceeded", wantReason: "DEADLINE_EXCEEDED"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			before := len(cl.snapshot())
			h := Logging(cl)(func(ctx context.Context, req any) (any, error) {
				return map[string]string{"system_prompt": secret}, tc.err
			})
			ctx := transport.NewServerContext(context.Background(), fakeTransport{op: "/op/" + tc.name})
			_, err := h(ctx, map[string]string{"system_prompt": secret})
			if !errors.Is(err, tc.err) {
				t.Fatalf("err = %v, want %v", err, tc.err)
			}
			entries := cl.snapshot()
			if len(entries) != before+1 {
				t.Fatalf("expected new log entry")
			}
			e := entries[len(entries)-1]
			if e["operation"] != "/op/"+tc.name {
				t.Fatalf("operation = %v", e["operation"])
			}
			if e["code"] != tc.wantCode {
				t.Fatalf("code = %v, want %s", e["code"], tc.wantCode)
			}
			if e["reason"] != tc.wantReason {
				t.Fatalf("reason = %v, want %s", e["reason"], tc.wantReason)
			}
			if _, ok := e["duration_ms"]; !ok {
				t.Fatal("missing duration_ms")
			}
			if strings.Contains(fmt.Sprint(e), secret) {
				t.Fatalf("log leaked secret payload: %v", e)
			}
		})
	}
}

func TestChainOrderRecoversTimeoutAndLogs(t *testing.T) {
	cl := &captureLogger{}
	chain := Chain(cl, 200*time.Millisecond)
	if len(chain) != 3 {
		t.Fatalf("expected 3 middlewares, got %d", len(chain))
	}

	h := middleware.Chain(chain...)(func(ctx context.Context, req any) (any, error) {
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("expected deadline set before handler")
		}
		panic("handler panic")
	})

	_, err := h(context.Background(), "secret-req")
	if ke := kerrors.FromError(err); ke.Code != 500 || ke.Reason != ReasonInternalError {
		t.Fatalf("expected sanitized 500 from Chain, got %+v", ke)
	}
	if len(cl.snapshot()) == 0 {
		t.Fatal("expected panic log entry")
	}
}
