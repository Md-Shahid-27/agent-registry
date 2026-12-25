package registry

import (
	"context"

	"github.com/Md-Shahid-27/agent-registry/internal/domain/agent"
	domerr "github.com/Md-Shahid-27/agent-registry/internal/domain/errors"
	domreg "github.com/Md-Shahid-27/agent-registry/internal/domain/registry"
)

func (s *Service) lifecycle(id string) (domreg.LifecycleRepository, error) {
	if err := agent.ValidateAgentID(id); err != nil {
		return nil, err
	}
	repo, ok := s.repo.(domreg.LifecycleRepository)
	if !ok {
		return nil, domerr.Unavailable(domerr.ReasonStorageUnavailable, "Lifecycle storage unavailable")
	}
	return repo, nil
}

func (s *Service) SetArchived(ctx context.Context, id string, expected uint32, archived bool) error {
	repo, err := s.lifecycle(id)
	if err != nil {
		return err
	}
	if expected == 0 {
		return domerr.InvalidArgument(domerr.ReasonInvalidArgument, "Expected version is required")
	}
	return repo.SetArchived(ctx, id, expected, archived)
}

func (s *Service) IsArchived(ctx context.Context, id string) (bool, error) {
	repo, err := s.lifecycle(id)
	if err != nil {
		return false, err
	}
	return repo.IsArchived(ctx, id)
}

func (s *Service) ListAudit(ctx context.Context, id string, before int64, limit uint32) ([]domreg.AuditEvent, error) {
	repo, err := s.lifecycle(id)
	if err != nil {
		return nil, err
	}
	if before < 0 {
		return nil, domerr.InvalidArgument(domerr.ReasonInvalidArgument, "Invalid audit cursor")
	}
	size, err := agent.ValidatePageLimit(limit)
	if err != nil {
		return nil, err
	}
	return repo.ListAudit(ctx, id, before, size)
}
