// Package server constructs configured Kratos gRPC and HTTP servers for the
// agent registry without mutating global state.
package server

import (
	"crypto/tls"
	"net"
	"net/url"

	"github.com/go-kratos/kratos/v2/log"
	kgrpc "github.com/go-kratos/kratos/v2/transport/grpc"
	stdgrpc "google.golang.org/grpc"

	brainv1 "github.com/Md-Shahid-27/agent-registry/api/brain/v1"
	apiv1 "github.com/Md-Shahid-27/agent-registry/api/registry/v1"
	"github.com/Md-Shahid-27/agent-registry/internal/config"
	"github.com/Md-Shahid-27/agent-registry/internal/middleware"
	"github.com/Md-Shahid-27/agent-registry/internal/service"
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
	networkTLS *tls.Config,
	compatSvc *compat.Service,
	v1Svc *v1transport.Service,
	logger log.Logger,
	metrics *middleware.Metrics,
) *kgrpc.Server {
	opts := baseGRPCOptions(cfg, logger, metrics)
	opts = append(opts, kgrpc.Listener(listener))
	if listener.Addr().Network() == "unix" {
		// Kratos cannot infer an endpoint from a Unix socket path.
		opts = append(opts, kgrpc.Endpoint(&url.URL{Scheme: "unix", Path: listener.Addr().String()}))
	} else {
		auth := networkAuth{tokens: cfg.Tokens}
		opts = append(opts, kgrpc.UnaryInterceptor(auth.unary), kgrpc.StreamInterceptor(auth.stream))
		if networkTLS != nil {
			opts = append(opts, kgrpc.TLSConfig(networkTLS.Clone()))
		}
	}
	return buildGRPCServer(opts, compatSvc, v1Svc)
}

func baseGRPCOptions(cfg config.ServerConfig, logger log.Logger, metrics *middleware.Metrics) []kgrpc.ServerOption {
	if metrics == nil {
		metrics = new(middleware.Metrics)
	}
	grpcOpts := []stdgrpc.ServerOption{
		stdgrpc.MaxConcurrentStreams(128),
	}
	if cfg.MaxRecvMsgBytes > 0 {
		grpcOpts = append(grpcOpts, stdgrpc.MaxRecvMsgSize(cfg.MaxRecvMsgBytes))
	}
	return []kgrpc.ServerOption{
		kgrpc.Timeout(0), // Enforced by middleware.Timeout so shorter caller deadlines survive cleanly.
		kgrpc.Middleware(metrics.Chain(logger, cfg.RPCTimeout)...),
		kgrpc.Options(grpcOpts...),
	}
}

// RegisterBrainGRPC attaches the v2 BrainService gRPC handlers to srv.
func RegisterBrainGRPC(srv *kgrpc.Server, brainSvc *service.BrainService) {
	if srv != nil && brainSvc != nil {
		brainv1.RegisterBrainServiceServer(srv, brainSvc)
	}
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
