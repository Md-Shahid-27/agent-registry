package v1

import (
	"context"
	"time"

	api "github.com/Md-Shahid-27/agent-registry/api/registry/v1"
)

func (s *Service) ArchiveAgent(ctx context.Context, req *api.ArchiveRequest) (*api.LifecycleState, error) {
	if req == nil {
		return nil, api.ErrorInvalidArgument("Request is required")
	}
	return s.setArchived(ctx, req, true)
}

func (s *Service) UnarchiveAgent(ctx context.Context, req *api.ArchiveRequest) (*api.LifecycleState, error) {
	if req == nil {
		return nil, api.ErrorInvalidArgument("Request is required")
	}
	return s.setArchived(ctx, req, false)
}

func (s *Service) setArchived(ctx context.Context, req *api.ArchiveRequest, archived bool) (*api.LifecycleState, error) {
	if err := s.svc.SetArchived(ctx, req.GetAgentId(), req.GetExpectedVersion(), archived); err != nil {
		return nil, ToKratosError(err)
	}
	return &api.LifecycleState{AgentId: req.AgentId, Archived: archived}, nil
}

func (s *Service) GetLifecycle(ctx context.Context, req *api.AgentKey) (*api.LifecycleState, error) {
	if req == nil {
		return nil, api.ErrorInvalidArgument("Request is required")
	}
	archived, err := s.svc.IsArchived(ctx, req.GetAgentId())
	if err != nil {
		return nil, ToKratosError(err)
	}
	return &api.LifecycleState{AgentId: req.AgentId, Archived: archived}, nil
}

func (s *Service) ListAudit(ctx context.Context, req *api.AuditRequest) (*api.AuditPage, error) {
	if req == nil {
		return nil, api.ErrorInvalidArgument("Request is required")
	}
	events, err := s.svc.ListAudit(ctx, req.GetAgentId(), req.GetBeforeId(), req.GetLimit())
	if err != nil {
		return nil, ToKratosError(err)
	}
	page := &api.AuditPage{}
	for _, e := range events {
		page.Events = append(page.Events, &api.AuditEvent{Id: e.ID, AgentId: e.AgentID, Version: e.Version, Actor: e.Actor, System: e.System, Action: e.Action, CreatedAt: e.CreatedAt.UTC().Format(time.RFC3339Nano)})
	}
	return page, nil
}
