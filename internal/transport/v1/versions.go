package v1

import (
	"context"

	apiv1 "github.com/Md-Shahid-27/agent-registry/api/registry/v1"
	registrysvc "github.com/Md-Shahid-27/agent-registry/internal/service/registry"
)

func (s *Service) CloneAgent(ctx context.Context, req *apiv1.CloneRequest) (*apiv1.Revision, error) {
	if req == nil {
		return nil, apiv1.ErrorInvalidArgument("Request is required")
	}
	source := registrysvc.VersionInput{AgentID: req.AgentId, Version: req.SourceVersion}
	rev, err := s.svc.Clone(ctx, source, req.TargetAgentId, req.CopyAccess)
	if err != nil {
		return nil, ToKratosError(err)
	}
	return revisionToProto(rev), nil
}

// CompareVersions reports only field names, preserving optional scalar presence.
func (s *Service) CompareVersions(ctx context.Context, req *apiv1.CompareRequest) (*apiv1.ConfigDiff, error) {
	if req == nil || req.FromVersion == 0 || req.ToVersion == 0 {
		return nil, apiv1.ErrorInvalidArgument("Choose two explicit versions")
	}
	from, err := s.svc.Get(ctx, registrysvc.VersionInput{AgentID: req.AgentId, Version: req.FromVersion})
	if err != nil {
		return nil, ToKratosError(err)
	}
	to, err := s.svc.Get(ctx, registrysvc.VersionInput{AgentID: req.AgentId, Version: req.ToVersion})
	if err != nil {
		return nil, ToKratosError(err)
	}
	a, b := configToProto(from.Config).ProtoReflect(), configToProto(to.Config).ProtoReflect()
	diff := &apiv1.ConfigDiff{}
	fields := a.Descriptor().Fields()
	for i := 0; i < fields.Len(); i++ {
		f := fields.Get(i)
		if a.Has(f) != b.Has(f) || !a.Get(f).Equal(b.Get(f)) {
			diff.ChangedFields = append(diff.ChangedFields, string(f.Name()))
		}
	}
	return diff, nil
}
