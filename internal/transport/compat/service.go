// Package compat implements the backward-compatible agents.v1.AgentRegistry
// gRPC service used by sibling repositories over the private Unix socket.
package compat

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	registrysvc "github.com/Md-Shahid-27/agent-registry/internal/service/registry"
	api "github.com/Md-Shahid-27/agent-registry/registry_api"
)

var _ api.AgentRegistryServer = (*Service)(nil)

// Service adapts *registrysvc.Service to agents.v1.AgentRegistryServer.
type Service struct {
	api.UnimplementedAgentRegistryServer
	svc *registrysvc.Service
}

// New constructs a backward-compatible agents.v1.AgentRegistryServer.
func New(svc *registrysvc.Service) *Service {
	return &Service{svc: svc}
}

func (s *Service) CreateAgent(ctx context.Context, req *api.CreateRequest) (*api.Revision, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "Request is required")
	}
	cfg, _ := configToDomain(req.Config)
	rev, err := s.svc.Create(ctx, registrysvc.CreateInput{
		AgentID: req.AgentId,
		Config:  cfg,
	})
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return revisionToProto(rev), nil
}

func (s *Service) DraftAgent(ctx context.Context, req *api.DraftRequest) (*api.Revision, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "Request is required")
	}
	cfg, _ := configToDomain(req.Config)
	rev, err := s.svc.Draft(ctx, registrysvc.DraftInput{
		AgentID:         req.AgentId,
		ExpectedVersion: req.ExpectedVersion,
		Config:          cfg,
	})
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return revisionToProto(rev), nil
}

func (s *Service) UpdateAgent(ctx context.Context, req *api.UpdateRequest) (*api.Revision, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "Request is required")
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
		return nil, ToGRPCError(err)
	}
	return revisionToProto(rev), nil
}

func (s *Service) ListVersions(ctx context.Context, req *api.HistoryRequest) (*api.AgentList, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "Request is required")
	}
	revs, err := s.svc.ListVersions(ctx, registrysvc.ListVersionsInput{
		AgentID:       req.AgentId,
		BeforeVersion: req.BeforeVersion,
		Limit:         req.Limit,
	})
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return revisionsToProtoList(revs), nil
}

func (s *Service) RestoreVersion(ctx context.Context, req *api.RestoreRequest) (*api.Revision, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "Request is required")
	}
	rev, err := s.svc.Restore(ctx, registrysvc.RestoreInput{
		AgentID:         req.AgentId,
		ExpectedVersion: req.ExpectedVersion,
		SourceVersion:   req.SourceVersion,
	})
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return revisionToProto(rev), nil
}

func (s *Service) ListModels(ctx context.Context, req *api.ModelQuery) (*api.ModelList, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "Request is required")
	}
	return &api.ModelList{Models: s.svc.ListModels(ctx)}, nil
}

func (s *Service) PublishAgent(ctx context.Context, req *api.VersionRequest) (*api.Revision, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "Request is required")
	}
	rev, err := s.svc.Publish(ctx, registrysvc.VersionInput{
		AgentID: req.AgentId,
		Version: req.Version,
	})
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return revisionToProto(rev), nil
}

func (s *Service) GetAgent(ctx context.Context, req *api.VersionRequest) (*api.Revision, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "Request is required")
	}
	rev, err := s.svc.Get(ctx, registrysvc.VersionInput{
		AgentID: req.AgentId,
		Version: req.Version,
	})
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return revisionToProto(rev), nil
}

func (s *Service) ListAgents(ctx context.Context, req *api.ListRequest) (*api.AgentList, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "Request is required")
	}
	revs, err := s.svc.ListAgents(ctx, registrysvc.ListAgentsInput{
		AfterID: req.AfterId,
		Limit:   req.Limit,
	})
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return revisionsToProtoList(revs), nil
}

func (s *Service) SelectConfig(ctx context.Context, req *api.Selection) (*api.Revision, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "Request is required")
	}
	rev, err := s.svc.SelectConfig(ctx, registrysvc.SelectInput{
		System:  req.System,
		AgentID: req.AgentId,
		Version: req.Version,
	})
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return revisionToProto(rev), nil
}

func (s *Service) ResolveAgent(ctx context.Context, req *api.ResolveRequest) (*api.Revision, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "Request is required")
	}
	rev, err := s.svc.Resolve(ctx, resolveRequestToInput(req))
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return revisionToProto(rev), nil
}
