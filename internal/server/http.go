package server

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	stdhttp "net/http"
	"sync"
	"time"

	"github.com/go-kratos/kratos/v2/log"
	khttp "github.com/go-kratos/kratos/v2/transport/http"

	brainv1 "github.com/Md-Shahid-27/agent-registry/api/brain/v1"
	apiv1 "github.com/Md-Shahid-27/agent-registry/api/registry/v1"
	"github.com/Md-Shahid-27/agent-registry/internal/config"
	"github.com/Md-Shahid-27/agent-registry/internal/middleware"
	"github.com/Md-Shahid-27/agent-registry/internal/service"
	v1transport "github.com/Md-Shahid-27/agent-registry/internal/transport/v1"
)

const defaultHTTPMaxBodyBytes = 131072 // 128 KiB, matches default server.max_recv_msg_bytes

// NewHTTPServer constructs a Kratos HTTP server serving the RESTful
// agents.registry.v1.AgentRegistry endpoints plus /healthz and /readyz probes.
func NewHTTPServer(
	cfg config.ServerConfig,
	networkTLS *tls.Config,
	v1Svc *v1transport.Service,
	readyFn func(context.Context) error,
	logger log.Logger,
	metrics *middleware.Metrics,
) *khttp.Server {
	maxBody := cfg.MaxRecvMsgBytes
	if maxBody <= 0 {
		maxBody = defaultHTTPMaxBodyBytes
	}

	if metrics == nil {
		metrics = new(middleware.Metrics)
	}
	auth := networkAuth{tokens: cfg.Tokens}
	opts := []khttp.ServerOption{
		khttp.Address(cfg.HTTP.Addr),
		khttp.Timeout(0), // Enforced by middleware.Timeout so shorter caller deadlines survive cleanly.
		khttp.Middleware(metrics.Chain(logger, cfg.RPCTimeout)...),
		khttp.Filter(auth.httpFilter, maxBodySizeFilter(int64(maxBody))),
	}

	if networkTLS != nil {
		opts = append(opts, khttp.TLSConfig(networkTLS.Clone()))
	}
	srv := khttp.NewServer(opts...)
	// Protect against Slowloris / stalled connections at the net/http layer.
	if srv.Server != nil {
		readTimeout := cfg.RPCTimeout + 5*time.Second
		if readTimeout <= 0 {
			readTimeout = 10 * time.Second
		}
		srv.Server.ReadHeaderTimeout = 5 * time.Second
		srv.Server.ReadTimeout = readTimeout
		srv.Server.WriteTimeout = readTimeout
		srv.Server.IdleTimeout = 60 * time.Second
	}
	if v1Svc != nil {
		apiv1.RegisterAgentRegistryHTTPServer(srv, v1Svc)
	}

	srv.HandleFunc("/metrics", metrics.ServeHTTP)
	srv.HandleFunc("/healthz", handleHealthz)
	srv.HandleFunc("/readyz", handleReadyz(readyFn, cfg.RPCTimeout))

	return srv
}

// RegisterBrainHTTP attaches the v2 BrainService HTTP handlers to srv.
func RegisterBrainHTTP(srv *khttp.Server, brainSvc *service.BrainService) {
	if srv != nil && brainSvc != nil {
		brainv1.RegisterBrainServiceHTTPServer(srv, brainSvc)
	}
}

func maxBodySizeFilter(limit int64) khttp.FilterFunc {
	return func(next stdhttp.Handler) stdhttp.Handler {
		return stdhttp.HandlerFunc(func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
			if r.Body != nil {
				r.Body = stdhttp.MaxBytesReader(w, r.Body, limit)
			}
			next.ServeHTTP(w, r)
		})
	}
}

func handleHealthz(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	if r.Method != stdhttp.MethodGet && r.Method != stdhttp.MethodHead {
		w.WriteHeader(stdhttp.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, stdhttp.StatusOK, map[string]string{"status": "ok"})
}

func handleReadyz(readyFn func(context.Context) error, timeout time.Duration) stdhttp.HandlerFunc {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	type probe struct {
		done chan struct{}
		err  error
	}
	var (
		mu       sync.Mutex
		inFlight *probe
	)
	return func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		if r.Method != stdhttp.MethodGet && r.Method != stdhttp.MethodHead {
			w.WriteHeader(stdhttp.StatusMethodNotAllowed)
			return
		}
		if readyFn != nil {
			// Coalesce concurrent /readyz calls into one bounded DB ping without serving stale results.
			// Use a detached bounded context so one caller canceling cannot poison healthy followers.
			mu.Lock()
			p := inFlight
			leader := false
			if p == nil {
				p = &probe{done: make(chan struct{}), err: errors.New("readyz probe aborted")}
				inFlight = p
				leader = true
			}
			mu.Unlock()

			if leader {
				func() {
					defer func() {
						if recover() != nil {
							p.err = errors.New("readyz probe panicked")
						}
						mu.Lock()
						inFlight = nil
						close(p.done)
						mu.Unlock()
					}()
					probeCtx, cancel := context.WithTimeout(context.Background(), timeout)
					defer cancel()
					p.err = readyFn(probeCtx)
				}()
			} else {
				select {
				case <-p.done:
				case <-r.Context().Done():
					writeJSON(w, stdhttp.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
					return
				}
			}

			if p.err != nil {
				writeJSON(w, stdhttp.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
				return
			}
		}
		writeJSON(w, stdhttp.StatusOK, map[string]string{"status": "ready"})
	}
}

func writeJSON(w stdhttp.ResponseWriter, statusCode int, payload map[string]string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(payload)
}
