// Package server constructs configured Kratos gRPC and HTTP servers for the
// agent registry without mutating global state.
package server

import (
	"net"
	"net/url"

	"github.com/go-kratos/kratos/v2/log"
	kgrpc "github.com/go-kratos/kratos/v2/transport/grpc"
	stdgrpc "google.golang.org/grpc"

	apiv1 "github.com/Md-Shahid-27/agent-registry/api/registry/v1"
	"github.com/Md-Shahid-27/agent-registry/internal/config"
	"github.com/Md-Shahid-27/agent-registry/internal/middleware"
	"github.com/Md-Shahid-27/agent-registry/internal/transport/compat"
	v1transport "github.com/Md-Shahid-27/agent-registry/internal/transport/v1"
	api "github.com/Md-Shahid-27/agent-registry/registry_api"
)

// NewGRPCServer constructs a Kratos gRPC server bound to listener (for example,
// a hardened private Unix socket) serving both agents.v1.AgentRegistry and
// agents.registry.v1.AgentRegistry.
func NewGRPCServer(
	cfg config.ServerConfig,
	listener net.Listener,
	compatSvc *compat.Service,
	v1Svc *v1transport.Service,
	logger log.Logger,
) *kgrpc.Server {
	opts := baseGRPCOptions(cfg, logger)
	if listener != nil {
		opts = append(opts, kgrpc.Listener(listener))
		// Kratos's default host.Extract fails on Unix socket addresses (no TCP port).
		// Setting Endpoint explicitly prevents Start/Endpoint from failing.
		if listener.Addr() != nil && listener.Addr().Network() == "unix" {
			opts = append(opts, kgrpc.Endpoint(&url.URL{
				Scheme: "unix",
				Path:   listener.Addr().String(),
			}))
		}
	}
	return buildGRPCServer(opts, compatSvc, v1Svc)
}

// NewGRPCServerOnAddr constructs a Kratos gRPC server bound to TCP addr serving
// both agents.v1.AgentRegistry and agents.registry.v1.AgentRegistry.
func NewGRPCServerOnAddr(
	cfg config.ServerConfig,
	addr string,
	compatSvc *compat.Service,
	v1Svc *v1transport.Service,
	logger log.Logger,
) *kgrpc.Server {
	opts := baseGRPCOptions(cfg, logger)
	if addr != "" {
		opts = append(opts, kgrpc.Address(addr))
	}
	return buildGRPCServer(opts, compatSvc, v1Svc)
}

func baseGRPCOptions(cfg config.ServerConfig, logger log.Logger) []kgrpc.ServerOption {
	opts := []kgrpc.ServerOption{
		kgrpc.Timeout(0), // Enforced by middleware.Timeout so shorter caller deadlines survive cleanly.
		kgrpc.Middleware(middleware.Chain(logger, cfg.RPCTimeout)...),
	}
	if cfg.MaxRecvMsgBytes > 0 {
		opts = append(opts, kgrpc.Options(stdgrpc.MaxRecvMsgSize(cfg.MaxRecvMsgBytes)))
	}
	return opts
}

func buildGRPCServer(
	opts []kgrpc.ServerOption,
	compatSvc *compat.Service,
	v1Svc *v1transport.Service,
) *kgrpc.Server {
	srv := kgrpc.NewServer(opts...)
	if compatSvc != nil {
		api.RegisterAgentRegistryServer(srv, compatSvc)
	}
	if v1Svc != nil {
		apiv1.RegisterAgentRegistryServer(srv, v1Svc)
	}
	return srv
}
