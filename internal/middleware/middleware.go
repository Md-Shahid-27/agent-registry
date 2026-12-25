// Package middleware provides Kratos server middleware for recovery,
// deadline enforcement, and structured payload-safe logging.
package middleware

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	stdlog "log"
	"runtime"
	"strconv"
	"time"

	kerrors "github.com/go-kratos/kratos/v2/errors"
	"github.com/go-kratos/kratos/v2/log"
	"github.com/go-kratos/kratos/v2/middleware"
	"github.com/go-kratos/kratos/v2/transport"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const (
	// ReasonInternalError is the sanitized reason returned when a panic is recovered.
	ReasonInternalError = "INTERNAL_ERROR"
	// MessageInternalError is the sanitized client-facing message for panics.
	MessageInternalError = "Internal registry error"
)

// Recovery returns a middleware that catches panics, logs only the operation,
// panic value, and stack trace via logger (never request payloads), and returns
// a sanitized internal error to the caller.
func Recovery(logger log.Logger) middleware.Middleware {
	helper := log.NewHelper(safeLogger(logger))
	return func(handler middleware.Handler) middleware.Handler {
		return func(ctx context.Context, req any) (reply any, err error) {
			defer func() {
				if rerr := recover(); rerr != nil {
					buf := make([]byte, 64<<10)
					n := runtime.Stack(buf, false)
					helper.WithContext(ctx).Errorw(
						"msg", "panic recovered",
						"operation", operationOf(ctx),
						"panic", rerr,
						"stack", string(buf[:n]),
					)
					reply = nil
					err = kerrors.InternalServer(ReasonInternalError, MessageInternalError)
				}
			}()
			return handler(ctx, req)
		}
	}
}

// Timeout enforces a maximum RPC duration d while preserving any shorter
// deadline already attached to ctx. Non-positive durations are a no-op.
func Timeout(d time.Duration) middleware.Middleware {
	return func(handler middleware.Handler) middleware.Handler {
		if d <= 0 {
			return handler
		}
		return func(ctx context.Context, req any) (any, error) {
			ctx, cancel := context.WithTimeout(ctx, d)
			defer cancel()
			return handler(ctx, req)
		}
	}
}

// Logging records operation, duration_ms, code, and reason for every RPC.
// Request and response payloads (prompts, configs, tool lists) are never logged.
func Logging(logger log.Logger) middleware.Middleware {
	helper := log.NewHelper(safeLogger(logger))
	return func(handler middleware.Handler) middleware.Handler {
		return func(ctx context.Context, req any) (any, error) {
			start := time.Now()
			reply, err := handler(ctx, req)
			durationMS := time.Since(start).Milliseconds()

			code, reason := classifyError(err)
			op := operationOf(ctx)
			kv := []any{
				"msg", "rpc",
				"operation", op,
				"duration_ms", durationMS,
				"code", code,
				"reason", reason,
			}

			if ids := metadata.ValueFromIncomingContext(ctx, "x-job-id"); len(ids) == 1 && len(ids[0]) == 32 {
				if _, err := hex.DecodeString(ids[0]); err == nil {
					kv = append(kv, "job_id", ids[0])
				}
			}
			l := helper.WithContext(ctx)
			if err != nil {
				l.Warnw(kv...)
			} else {
				l.Infow(kv...)
			}
			return reply, err
		}
	}
}

// Chain returns the standard server middleware stack in order:
// Recovery -> Timeout -> Logging.
func Chain(logger log.Logger, timeout time.Duration) []middleware.Middleware {
	return []middleware.Middleware{
		Recovery(logger),
		Timeout(timeout),
		Logging(logger),
	}
}

func safeLogger(logger log.Logger) log.Logger {
	if logger != nil {
		return logger
	}
	return log.NewStdLogger(stdlog.New(io.Discard, "", 0).Writer())
}

func operationOf(ctx context.Context) string {
	if tr, ok := transport.FromServerContext(ctx); ok {
		return tr.Operation()
	}
	return ""
}

func classifyError(err error) (code string, reason string) {
	if err == nil {
		return "OK", ""
	}
	var ke *kerrors.Error
	if errors.As(err, &ke) {
		return strconv.Itoa(int(ke.Code)), ke.Reason
	}
	if st, ok := status.FromError(err); ok {
		return st.Code().String(), ""
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "DeadlineExceeded", "DEADLINE_EXCEEDED"
	}
	if errors.Is(err, context.Canceled) {
		return "Canceled", "CLIENT_CLOSED"
	}
	return "UNKNOWN", ""
}
