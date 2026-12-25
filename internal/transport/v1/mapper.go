package v1

import (
	"context"
	"errors"

	kerrors "github.com/go-kratos/kratos/v2/errors"
	"google.golang.org/protobuf/reflect/protoreflect"

	apiv1 "github.com/Md-Shahid-27/agent-registry/api/registry/v1"
	"github.com/Md-Shahid-27/agent-registry/internal/domain/agent"
	domerr "github.com/Md-Shahid-27/agent-registry/internal/domain/errors"
	registrysvc "github.com/Md-Shahid-27/agent-registry/internal/service/registry"
)

const (
	defaultInternalMessage    = "Internal registry error"
	defaultUnavailableMessage = "Registry storage unavailable"
	defaultDataLossMessage    = "Stored configuration is invalid"
)

// configToDomain copies all known fields from an agents.registry.v1.Configuration
// into the pure domain Configuration and records field presence via ProtoReflect.
// Unknown protobuf fields are never copied.
func configToDomain(src *apiv1.Configuration) (agent.Configuration, map[string]bool) {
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

func configToProto(src agent.Configuration) *apiv1.Configuration {
	out := &apiv1.Configuration{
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
		out.Access = make([]*apiv1.ToolAccess, len(src.Access))
		for i, entry := range src.Access {
			ta := &apiv1.ToolAccess{Server: entry.Server}
			if len(entry.Tools) > 0 {
				ta.Tools = make([]string, len(entry.Tools))
				copy(ta.Tools, entry.Tools)
			}
			out.Access[i] = ta
		}
	}
	return out
}

func revisionToProto(src *agent.Revision) *apiv1.Revision {
	if src == nil {
		return nil
	}
	return &apiv1.Revision{
		AgentId: src.AgentID,
		Version: src.Version,
		Status:  statusToProto(src.Status),
		Config:  configToProto(src.Config),
	}
}

func revisionsToProtoList(revs []*agent.Revision) *apiv1.AgentList {
	out := &apiv1.AgentList{}
	if len(revs) > 0 {
		out.Agents = make([]*apiv1.Revision, 0, len(revs))
		for _, rev := range revs {
			if rev != nil {
				out.Agents = append(out.Agents, revisionToProto(rev))
			}
		}
	}
	return out
}

func statusToProto(s agent.Status) apiv1.Revision_Status {
	switch s {
	case agent.StatusDraft:
		return apiv1.Revision_DRAFT
	case agent.StatusPublished:
		return apiv1.Revision_PUBLISHED
	default:
		return apiv1.Revision_UNSPECIFIED
	}
}

func resolveRequestToInput(req *apiv1.ResolveRequest) registrysvc.ResolveInput {
	in := registrysvc.ResolveInput{Version: req.Version}
	switch s := req.Selector.(type) {
	case *apiv1.ResolveRequest_AgentId:
		in.Selector = registrysvc.SelectorAgentID
		in.AgentID = s.AgentId
	case *apiv1.ResolveRequest_System:
		in.Selector = registrysvc.SelectorSystem
		in.System = s.System
	default:
		in.Selector = registrysvc.SelectorUnspecified
	}
	return in
}

// ToKratosError translates domain and context errors into typed Kratos errors
// generated from api/registry/v1/error_reason.proto.
func ToKratosError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) {
		return kerrors.New(499, "CLIENT_CLOSED", "Request canceled")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return kerrors.GatewayTimeout("DEADLINE_EXCEEDED", "Request timed out")
	}

	var domErr *domerr.Error
	if !errors.As(err, &domErr) {
		return apiv1.ErrorInternalError("%s", defaultInternalMessage)
	}

	switch domErr.Reason {
	case domerr.ReasonInvalidAgentID:
		return apiv1.ErrorInvalidAgentId("%s", domErr.Message)
	case domerr.ReasonInvalidSystemName:
		return apiv1.ErrorInvalidSystemName("%s", domErr.Message)
	case domerr.ReasonConfigInvalid:
		return apiv1.ErrorConfigInvalid("%s", domErr.Message)
	case domerr.ReasonModelUnavailable:
		return apiv1.ErrorModelUnavailable("%s", domErr.Message)
	case domerr.ReasonAgentNotFound:
		return apiv1.ErrorAgentNotFound("%s", domErr.Message)
	case domerr.ReasonNotFound:
		return apiv1.ErrorVersionNotFound("%s", domErr.Message)
	case domerr.ReasonAgentExists:
		return apiv1.ErrorAgentExists("%s", domErr.Message)
	case domerr.ReasonStaleVersion:
		return apiv1.ErrorStaleVersion("%s", domErr.Message)
	case domerr.ReasonVersionLimit:
		return apiv1.ErrorVersionLimit("%s", domErr.Message)
	case domerr.ReasonFailedPrecondition:
		return apiv1.ErrorFailedPrecondition("%s", domErr.Message)
	case domerr.ReasonDataCorrupt:
		return apiv1.ErrorDataCorrupt("%s", defaultDataLossMessage)
	case domerr.ReasonStorageUnavailable:
		return apiv1.ErrorStorageUnavailable("%s", defaultUnavailableMessage)
	case domerr.ReasonInternal:
		return apiv1.ErrorInternalError("%s", defaultInternalMessage)
	case domerr.ReasonInvalidArgument, domerr.ReasonInvalidModel, domerr.ReasonInvalidPageLimit, domerr.ReasonInvalidPatch:
		return apiv1.ErrorInvalidArgument("%s", domErr.Message)
	}

	switch domErr.Code {
	case domerr.CodeInvalidArgument:
		return apiv1.ErrorInvalidArgument("%s", domErr.Message)
	case domerr.CodeNotFound:
		return apiv1.ErrorAgentNotFound("%s", domErr.Message)
	case domerr.CodeAlreadyExists:
		return apiv1.ErrorAgentExists("%s", domErr.Message)
	case domerr.CodeAborted:
		return apiv1.ErrorStaleVersion("%s", domErr.Message)
	case domerr.CodeFailedPrecondition:
		return apiv1.ErrorFailedPrecondition("%s", domErr.Message)
	case domerr.CodeResourceExhausted:
		return apiv1.ErrorVersionLimit("%s", domErr.Message)
	case domerr.CodeDataLoss:
		return apiv1.ErrorDataCorrupt("%s", defaultDataLossMessage)
	case domerr.CodeUnavailable:
		return apiv1.ErrorStorageUnavailable("%s", defaultUnavailableMessage)
	default:
		return apiv1.ErrorInternalError("%s", defaultInternalMessage)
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
