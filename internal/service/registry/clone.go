package registry

import (
	"context"

	"github.com/Md-Shahid-27/agent-registry/internal/domain/agent"
	domerr "github.com/Md-Shahid-27/agent-registry/internal/domain/errors"
)

// Clone creates an independent first draft from an immutable configuration.
// It never copies publication status or system pins.
func (s *Service) Clone(ctx context.Context, source VersionInput, target string, copyAccess bool) (*agent.Revision, error) {
	if source.Version == 0 {
		return nil, domerr.InvalidArgument(domerr.ReasonInvalidArgument, "Choose a source version")
	}
	rev, err := s.Get(ctx, source)
	if err != nil {
		return nil, err
	}
	cfg := rev.Config.Clone()
	if !copyAccess {
		cfg.Access = nil
	}
	return s.Create(ctx, CreateInput{AgentID: target, Config: cfg})
}
