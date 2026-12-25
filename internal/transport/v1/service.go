// Package v1 implements both the Kratos gRPC and HTTP handlers for
// agents.registry.v1.AgentRegistry backed by *registrysvc.Service.
package v1

import (
	"context"

	apiv1 "github.com/Md-Shahid-27/agent-registry/api/registry/v1"
	registrysvc "github.com/Md-Shahid-27/agent-registry/internal/service/registry"
)

var (
	_ apiv1.AgentRegistryServer     = (*Service)(nil)
	_ apiv1.AgentRegistryHTTPServer = (*Service)(nil)
)

// Service adapts *registrysvc.Service to agents.registry.v1 gRPC and HTTP servers.
type Service struct {
	apiv1.UnimplementedAgentRegistryServer
	svc *registrysvc.Service
}

// New constructs a v1 AgentRegistry service adapter.
func New(svc *registrysvc.Service) *Service {
	return &Service{svc: svc}
}

func (s *Service) CreateAgent(ctx context.Context, req *apiv1.CreateRequest) (*apiv1.Revision, error) {
	if req == nil {
		return nil, apiv1.ErrorInvalidArgument("Request is required")
	}
	cfg, _ := configToDomain(req.Config)
	rev, err := s.svc.Create(ctx, registrysvc.CreateInput{
		AgentID: req.AgentId,
		Config:  cfg,
	})
	if err != nil {
		return nil, ToKratosError(err)
	}
	return revisionToProto(rev), nil
}

func (s *Service) DraftAgent(ctx context.Context, req *apiv1.DraftRequest) (*apiv1.Revision, error) {
	if req == nil {
		return nil, apiv1.ErrorInvalidArgument("Request is required")
	}
	cfg, _ := configToDomain(req.Config)
	rev, err := s.svc.Draft(ctx, registrysvc.DraftInput{
		AgentID:         req.AgentId,
		ExpectedVersion: req.ExpectedVersion,
		Config:          cfg,
	})
	if err != nil {
		return nil, ToKratosError(err)
	}
	return revisionToProto(rev), nil
}

func (s *Service) UpdateAgent(ctx context.Context, req *apiv1.UpdateRequest) (*apiv1.Revision, error) {
	if req == nil {
		return nil, apiv1.ErrorInvalidArgument("Request is required")
	}
	cfg, present := configToDomain(req.Config)
	rev, err := s.svc.Update(ctx, registrysvc.UpdateInput{
		AgentID:         req.AgentId,
		ExpectedVersion: req.ExpectedVersion,
		Fields:          req.Fields,
		Config:          cfg,
		Present:         present,
	})
	if err != nil {
		return nil, ToKratosError(err)
	}
	return revisionToProto(rev), nil
}

func (s *Service) RestoreVersion(ctx context.Context, req *apiv1.RestoreRequest) (*apiv1.Revision, error) {
	if req == nil {
		return nil, apiv1.ErrorInvalidArgument("Request is required")
	}
	rev, err := s.svc.Restore(ctx, registrysvc.RestoreInput{
		AgentID:         req.AgentId,
		ExpectedVersion: req.ExpectedVersion,
		SourceVersion:   req.SourceVersion,
	})
	if err != nil {
		return nil, ToKratosError(err)
	}
	return revisionToProto(rev), nil
}

func (s *Service) PublishAgent(ctx context.Context, req *apiv1.VersionRequest) (*apiv1.Revision, error) {
	if req == nil {
		return nil, apiv1.ErrorInvalidArgument("Request is required")
	}
	rev, err := s.svc.Publish(ctx, registrysvc.VersionInput{
		AgentID: req.AgentId,
		Version: req.Version,
	})
	if err != nil {
		return nil, ToKratosError(err)
	}
	return revisionToProto(rev), nil
}

func (s *Service) GetAgent(ctx context.Context, req *apiv1.VersionRequest) (*apiv1.Revision, error) {
	if req == nil {
		return nil, apiv1.ErrorInvalidArgument("Request is required")
	}
	rev, err := s.svc.Get(ctx, registrysvc.VersionInput{
		AgentID: req.AgentId,
		Version: req.Version,
	})
	if err != nil {
		return nil, ToKratosError(err)
	}
	return revisionToProto(rev), nil
}

func (s *Service) ListAgents(ctx context.Context, req *apiv1.ListRequest) (*apiv1.AgentList, error) {
	if req == nil {
		return nil, apiv1.ErrorInvalidArgument("Request is required")
	}
	revs, err := s.svc.ListAgents(ctx, registrysvc.ListAgentsInput{
		AfterID: req.AfterId,
		Limit:   req.Limit,
	})
	if err != nil {
		return nil, ToKratosError(err)
	}
	return revisionsToProtoList(revs), nil
}

func (s *Service) ListVersions(ctx context.Context, req *apiv1.HistoryRequest) (*apiv1.AgentList, error) {
	if req == nil {
		return nil, apiv1.ErrorInvalidArgument("Request is required")
	}
	revs, err := s.svc.ListVersions(ctx, registrysvc.ListVersionsInput{
		AgentID:       req.AgentId,
		BeforeVersion: req.BeforeVersion,
		Limit:         req.Limit,
	})
	if err != nil {
		return nil, ToKratosError(err)
	}
	return revisionsToProtoList(revs), nil
}

func (s *Service) ListModels(ctx context.Context, req *apiv1.ModelQuery) (*apiv1.ModelList, error) {
	if req == nil {
		return nil, apiv1.ErrorInvalidArgument("Request is required")
	}
	return &apiv1.ModelList{Models: s.svc.ListModels(ctx)}, nil
}

func (s *Service) SelectConfig(ctx context.Context, req *apiv1.Selection) (*apiv1.Revision, error) {
	if req == nil {
		return nil, apiv1.ErrorInvalidArgument("Request is required")
	}
	rev, err := s.svc.SelectConfig(ctx, registrysvc.SelectInput{
		System:  req.System,
		AgentID: req.AgentId,
		Version: req.Version,
	})
	if err != nil {
		return nil, ToKratosError(err)
	}
	return revisionToProto(rev), nil
}

func (s *Service) ResolveAgent(ctx context.Context, req *apiv1.ResolveRequest) (*apiv1.Revision, error) {
	if req == nil {
		return nil, apiv1.ErrorInvalidArgument("Request is required")
	}
	rev, err := s.svc.Resolve(ctx, resolveRequestToInput(req))
	if err != nil {
		return nil, ToKratosError(err)
	}
	return revisionToProto(rev), nil
}
