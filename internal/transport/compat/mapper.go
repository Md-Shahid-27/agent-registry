package compat

import (
	"context"
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/Md-Shahid-27/agent-registry/internal/domain/agent"
	domerr "github.com/Md-Shahid-27/agent-registry/internal/domain/errors"
	registrysvc "github.com/Md-Shahid-27/agent-registry/internal/service/registry"
	api "github.com/Md-Shahid-27/agent-registry/registry_api"
)

const (
	defaultInternalMessage    = "Internal registry error"
	defaultUnavailableMessage = "Registry storage unavailable"
	defaultDataLossMessage    = "Stored configuration is invalid"
)

// configToDomain copies all known fields from an agents.v1.Configuration into
// the pure domain Configuration and records field presence via ProtoReflect.
// Unknown protobuf fields are never copied.
func configToDomain(src *api.Configuration) (agent.Configuration, map[string]bool) {
	if src == nil {
		return agent.Configuration{}, nil
	}
	cfg := agent.Configuration{
		SystemPrompt:        src.SystemPrompt,
		Model:               src.Model,
		MaxSteps:            src.MaxSteps,
		TimeoutSeconds:      src.TimeoutSeconds,
		Temperature:         cloneFloat64Ptr(src.Temperature),
		TopP:                cloneFloat64Ptr(src.TopP),
		Seed:                cloneIntPtr(src.Seed),
		MaxCompletionTokens: src.MaxCompletionTokens,
		FrequencyPenalty:    cloneFloat64Ptr(src.FrequencyPenalty),
		PresencePenalty:     cloneFloat64Ptr(src.PresencePenalty),
		MaxTaskChars:        src.MaxTaskChars,
		ToolOutputChars:     src.ToolOutputChars,
		Provider:            src.Provider,
		DisableSandbox:      src.DisableSandbox,
		MaxToolCalls:        cloneIntPtr(src.MaxToolCalls),
	}
	if len(src.Access) > 0 {
		cfg.Access = make([]agent.ToolAccess, len(src.Access))
		for i, entry := range src.Access {
			if entry == nil {
				continue
			}
			ta := agent.ToolAccess{Server: entry.Server}
			if len(entry.Tools) > 0 {
				ta.Tools = make([]string, len(entry.Tools))
				copy(ta.Tools, entry.Tools)
			}
			cfg.Access[i] = ta
		}
	}

	present := make(map[string]bool)
	src.ProtoReflect().Range(func(fd protoreflect.FieldDescriptor, _ protoreflect.Value) bool {
		present[string(fd.Name())] = true
		return true
	})
	return cfg, present
}

func configToProto(src agent.Configuration) *api.Configuration {
	out := &api.Configuration{
		SystemPrompt:        src.SystemPrompt,
		Model:               src.Model,
		MaxSteps:            src.MaxSteps,
		TimeoutSeconds:      src.TimeoutSeconds,
		Temperature:         cloneFloat64Ptr(src.Temperature),
		TopP:                cloneFloat64Ptr(src.TopP),
		Seed:                cloneIntPtr(src.Seed),
		MaxCompletionTokens: src.MaxCompletionTokens,
		FrequencyPenalty:    cloneFloat64Ptr(src.FrequencyPenalty),
		PresencePenalty:     cloneFloat64Ptr(src.PresencePenalty),
		MaxTaskChars:        src.MaxTaskChars,
		ToolOutputChars:     src.ToolOutputChars,
		Provider:            src.Provider,
		DisableSandbox:      src.DisableSandbox,
		MaxToolCalls:        cloneIntPtr(src.MaxToolCalls),
	}
	if len(src.Access) > 0 {
		out.Access = make([]*api.ToolAccess, len(src.Access))
		for i, entry := range src.Access {
			ta := &api.ToolAccess{Server: entry.Server}
			if len(entry.Tools) > 0 {
				ta.Tools = make([]string, len(entry.Tools))
				copy(ta.Tools, entry.Tools)
			}
			out.Access[i] = ta
		}
	}
	return out
}

func revisionToProto(src *agent.Revision) *api.Revision {
	if src == nil {
		return nil
	}
	return &api.Revision{
		AgentId: src.AgentID,
		Version: src.Version,
		Status:  statusToProto(src.Status),
		Config:  configToProto(src.Config),
	}
}

func revisionsToProtoList(revs []*agent.Revision) *api.AgentList {
	out := &api.AgentList{}
	if len(revs) > 0 {
		out.Agents = make([]*api.Revision, 0, len(revs))
		for _, rev := range revs {
			if rev != nil {
				out.Agents = append(out.Agents, revisionToProto(rev))
			}
		}
	}
	return out
}

func statusToProto(s agent.Status) api.Revision_Status {
	switch s {
	case agent.StatusDraft:
		return api.Revision_DRAFT
	case agent.StatusPublished:
		return api.Revision_PUBLISHED
	default:
		return api.Revision_UNSPECIFIED
	}
}

func resolveRequestToInput(req *api.ResolveRequest) registrysvc.ResolveInput {
	in := registrysvc.ResolveInput{Version: req.Version}
	switch s := req.Selector.(type) {
	case *api.ResolveRequest_AgentId:
		in.Selector = registrysvc.SelectorAgentID
		in.AgentID = s.AgentId
	case *api.ResolveRequest_System:
		in.Selector = registrysvc.SelectorSystem
		in.System = s.System
	default:
		in.Selector = registrysvc.SelectorUnspecified
	}
	return in
}

// ToGRPCError translates domain and context errors into exact gRPC status errors
// matching agents.v1.AgentRegistry semantics without leaking internal details.
func ToGRPCError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return status.FromContextError(err).Err()
	}

	var domErr *domerr.Error
	if !errors.As(err, &domErr) {
		return status.Error(codes.Internal, defaultInternalMessage)
	}

	switch domErr.Code {
	case domerr.CodeInvalidArgument:
		return status.Error(codes.InvalidArgument, domErr.Message)
	case domerr.CodeNotFound:
		return status.Error(codes.NotFound, domErr.Message)
	case domerr.CodeAlreadyExists:
		return status.Error(codes.AlreadyExists, domErr.Message)
	case domerr.CodeAborted:
		return status.Error(codes.Aborted, domErr.Message)
	case domerr.CodeFailedPrecondition:
		return status.Error(codes.FailedPrecondition, domErr.Message)
	case domerr.CodeResourceExhausted:
		return status.Error(codes.ResourceExhausted, domErr.Message)
	case domerr.CodeDataLoss:
		return status.Error(codes.DataLoss, defaultDataLossMessage)
	case domerr.CodeUnavailable:
		return status.Error(codes.Unavailable, defaultUnavailableMessage)
	case domerr.CodeInternal:
		return status.Error(codes.Internal, defaultInternalMessage)
	default:
		return status.Error(codes.Internal, defaultInternalMessage)
	}
}

func cloneFloat64Ptr(v *float64) *float64 {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}

func cloneIntPtr[T int32 | uint32](v *T) *T {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}
