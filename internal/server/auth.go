package server

import (
	"context"
	"crypto/subtle"
	"net/http"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	brainv1 "github.com/Md-Shahid-27/agent-registry/api/brain/v1"
	apiv1 "github.com/Md-Shahid-27/agent-registry/api/registry/v1"
	"github.com/Md-Shahid-27/agent-registry/internal/config"
	domreg "github.com/Md-Shahid-27/agent-registry/internal/domain/registry"
	api "github.com/Md-Shahid-27/agent-registry/registry_api"
)

type networkAuth struct {
	tokens config.Tokens
}

func (a networkAuth) authorize(values []string, readOnly bool) codes.Code {
	if len(values) != 1 {
		return codes.Unauthenticated
	}
	scheme, token, ok := strings.Cut(values[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" {
		return codes.Unauthenticated
	}
	if subtle.ConstantTimeCompare([]byte(a.tokens.Admin), []byte(token)) == 1 {
		return codes.OK
	}
	if subtle.ConstantTimeCompare([]byte(a.tokens.Read), []byte(token)) != 1 {
		return codes.Unauthenticated
	}
	if !readOnly {
		return codes.PermissionDenied
	}
	return codes.OK
}

// Check credentials before decoding bodies or running application handlers.
func (a networkAuth) httpFilter(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
			next.ServeHTTP(w, r)
			return
		}
		switch a.authorize(r.Header.Values("Authorization"), r.Method == http.MethodGet) {
		case codes.OK:
			if r.Method != http.MethodGet {
				r = r.WithContext(domreg.WithActor(r.Context(), "admin"))
			}
			next.ServeHTTP(w, r)
		case codes.PermissionDenied:
			writeJSON(w, http.StatusForbidden, map[string]string{"reason": "PERMISSION_DENIED"})
		default:
			w.Header().Set("WWW-Authenticate", `Bearer realm="agent-registry"`)
			writeJSON(w, http.StatusUnauthorized, map[string]string{"reason": "UNAUTHENTICATED"})
		}
	})
}

// Only explicitly listed registry reads are available to the read role.
// New methods and Kratos diagnostic services default to administrator access.
func readRPC(method string) bool {
	switch method {
	case brainv1.BrainService_GetBrain_FullMethodName, brainv1.BrainService_ListBrains_FullMethodName,
		apiv1.AgentRegistry_GetLifecycle_FullMethodName, apiv1.AgentRegistry_ListAudit_FullMethodName, apiv1.AgentRegistry_CompareVersions_FullMethodName,
		api.AgentRegistry_GetAgent_FullMethodName, apiv1.AgentRegistry_GetAgent_FullMethodName,
		api.AgentRegistry_ListAgents_FullMethodName, apiv1.AgentRegistry_ListAgents_FullMethodName,
		api.AgentRegistry_ListVersions_FullMethodName, apiv1.AgentRegistry_ListVersions_FullMethodName,
		api.AgentRegistry_ListModels_FullMethodName, apiv1.AgentRegistry_ListModels_FullMethodName,
		api.AgentRegistry_ResolveAgent_FullMethodName, apiv1.AgentRegistry_ResolveAgent_FullMethodName:
		return true
	default:
		return false
	}
}

func (a networkAuth) checkRPC(ctx context.Context, method string) error {
	code := a.authorize(metadata.ValueFromIncomingContext(ctx, "authorization"), readRPC(method))
	return status.Error(code, code.String())
}

func (a networkAuth) unary(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
	if err := a.checkRPC(ctx, info.FullMethod); err != nil {
		return nil, err
	}
	if !readRPC(info.FullMethod) {
		ctx = domreg.WithActor(ctx, "admin")
	}
	return next(ctx, req)
}

func (a networkAuth) stream(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, next grpc.StreamHandler) error {
	if err := a.checkRPC(stream.Context(), info.FullMethod); err != nil {
		return err
	}
	return next(srv, stream)
}
