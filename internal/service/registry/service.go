package registry

import (
	"context"
	"errors"
	"io"
	"log/slog"

	"github.com/Md-Shahid-27/agent-registry/internal/domain/agent"
	domerr "github.com/Md-Shahid-27/agent-registry/internal/domain/errors"
	domreg "github.com/Md-Shahid-27/agent-registry/internal/domain/registry"
)

// Selector identifies which oneof branch is active in ResolveInput.
// Using an explicit enum lets the service distinguish an omitted selector from
// an explicitly provided empty agent_id or system name.
type Selector uint8

const (
	SelectorUnspecified Selector = iota
	SelectorAgentID
	SelectorSystem
)

// CreateInput holds parameters for creating version 1 of a new agent.
type CreateInput struct {
	AgentID string
	Config  agent.Configuration
}

// DraftInput holds parameters for appending a new full draft revision.
type DraftInput struct {
	AgentID         string
	ExpectedVersion uint32
	Config          agent.Configuration
}

// UpdateInput holds parameters for appending a field-masked draft revision.
type UpdateInput struct {
	AgentID         string
	ExpectedVersion uint32
	Fields          []string
	Config          agent.Configuration
	Present         map[string]bool
}

// RestoreInput holds parameters for copying a historical revision into a new draft.
type RestoreInput struct {
	AgentID         string
	ExpectedVersion uint32
	SourceVersion   uint32
}

// VersionInput identifies an agent and an optional revision version (0 means latest).
type VersionInput struct {
	AgentID string
	Version uint32
}

// ListAgentsInput holds cursor pagination parameters for listing agents.
type ListAgentsInput struct {
	AfterID string
	Limit   uint32
}

// ListVersionsInput holds cursor pagination parameters for listing agent revisions.
type ListVersionsInput struct {
	AgentID       string
	BeforeVersion uint32
	Limit         uint32
}

// SelectInput holds parameters for pinning a system to a published agent version.
type SelectInput struct {
	System  string
	AgentID string
	Version uint32
}

// ResolveInput identifies a published configuration by either agent ID (with
// optional version, 0 for latest published) or pinned system name.
type ResolveInput struct {
	Selector Selector
	AgentID  string
	System   string
	Version  uint32
}

// Service orchestrates validation, optimistic concurrency, transactions, and
// system pin resolution over a domain Repository and ModelCatalog.
type Service struct {
	repo   domreg.Repository
	models domreg.ModelCatalog
	logger *slog.Logger
}

// New constructs a Service with required repository and model catalog dependencies.
func New(repo domreg.Repository, models domreg.ModelCatalog, opts ...Option) (*Service, error) {
	if repo == nil {
		return nil, domerr.InvalidArgument(domerr.ReasonInvalidArgument, "Repository is required")
	}
	if models == nil {
		return nil, domerr.InvalidArgument(domerr.ReasonInvalidArgument, "Model catalog is required")
	}
	s := &Service{
		repo:   repo,
		models: models,
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s, nil
}

// Create validates the agent ID and configuration before opening a transaction,
// then inserts the agent head and version 1 draft atomically.
func (s *Service) Create(ctx context.Context, in CreateInput) (*agent.Revision, error) {
	if err := agent.ValidateAgentID(in.AgentID); err != nil {
		return nil, err
	}
	cfg := agent.Normalize(in.Config)
	if err := agent.ValidateWithModelCheck(cfg, s.models.Contains); err != nil {
		return nil, err
	}

	var result *agent.Revision
	err := s.repo.WithinTx(ctx, func(ctx context.Context, tx domreg.Tx) error {
		if err := tx.CreateHead(ctx, in.AgentID); err != nil {
			return err
		}
		rev, err := tx.InsertDraft(ctx, in.AgentID, 1, cfg)
		if err != nil {
			return err
		}
		result = rev
		return nil
	})
	if err != nil {
		result = nil
		s.logIfUnexpected(ctx, "create", in.AgentID, "", err)
		return nil, err
	}
	return result, nil
}

// Draft validates the configuration and appends a new draft revision if the
// agent's head matches ExpectedVersion.
func (s *Service) Draft(ctx context.Context, in DraftInput) (*agent.Revision, error) {
	if err := agent.ValidateAgentID(in.AgentID); err != nil {
		return nil, err
	}
	cfg := agent.Normalize(in.Config)
	if err := agent.ValidateWithModelCheck(cfg, s.models.Contains); err != nil {
		return nil, err
	}
	return s.edit(ctx, "draft", in.AgentID, in.ExpectedVersion, func(ctx context.Context, tx domreg.Tx, head uint32) (*agent.Revision, error) {
		return appendDraft(ctx, tx, in.AgentID, head, cfg)
	})
}

// Update applies a field-masked partial update onto ExpectedVersion and appends
// the resulting configuration as a new draft revision.
func (s *Service) Update(ctx context.Context, in UpdateInput) (*agent.Revision, error) {
	if err := agent.ValidateAgentID(in.AgentID); err != nil {
		return nil, err
	}
	return s.edit(ctx, "update", in.AgentID, in.ExpectedVersion, func(ctx context.Context, tx domreg.Tx, head uint32) (*agent.Revision, error) {
		current, err := tx.FindRevision(ctx, in.AgentID, in.ExpectedVersion)
		if err != nil {
			return nil, err
		}
		patched, err := agent.ApplyPatch(current.Config, in.Fields, in.Config, in.Present)
		if err != nil {
			return nil, err
		}
		cfg := agent.Normalize(patched)
		if err := agent.ValidateWithModelCheck(cfg, s.models.Contains); err != nil {
			return nil, err
		}
		return appendDraft(ctx, tx, in.AgentID, head, cfg)
	})
}

// Restore copies SourceVersion into a new draft revision after re-validating
// the normalized configuration against the current model catalog.
func (s *Service) Restore(ctx context.Context, in RestoreInput) (*agent.Revision, error) {
	if err := agent.ValidateAgentID(in.AgentID); err != nil {
		return nil, err
	}
	if in.SourceVersion == 0 {
		return nil, domerr.InvalidArgument(domerr.ReasonInvalidArgument, "Choose a source version")
	}
	return s.edit(ctx, "restore", in.AgentID, in.ExpectedVersion, func(ctx context.Context, tx domreg.Tx, head uint32) (*agent.Revision, error) {
		source, err := tx.FindRevision(ctx, in.AgentID, in.SourceVersion)
		if err != nil {
			return nil, err
		}
		cfg := agent.Normalize(source.Config)
		if err := agent.ValidateWithModelCheck(cfg, s.models.Contains); err != nil {
			return nil, err
		}
		return appendDraft(ctx, tx, in.AgentID, head, cfg)
	})
}

// Publish verifies the head matches Version, validates the revision against the
// current model catalog BEFORE marking it published, and commits publication.
func (s *Service) Publish(ctx context.Context, in VersionInput) (*agent.Revision, error) {
	if err := agent.ValidateAgentID(in.AgentID); err != nil {
		return nil, err
	}
	return s.edit(ctx, "publish", in.AgentID, in.Version, func(ctx context.Context, tx domreg.Tx, _ uint32) (*agent.Revision, error) {
		latest, err := tx.FindRevision(ctx, in.AgentID, in.Version)
		if err != nil {
			return nil, err
		}
		if err := agent.ValidateWithModelCheck(latest.Config, s.models.Contains); err != nil {
			return nil, err
		}
		return tx.Publish(ctx, in.AgentID, in.Version)
	})
}

// Get retrieves the requested revision (or the latest revision when Version is 0).
func (s *Service) Get(ctx context.Context, in VersionInput) (*agent.Revision, error) {
	if err := agent.ValidateAgentID(in.AgentID); err != nil {
		return nil, err
	}
	rev, err := s.repo.GetRevision(ctx, in.AgentID, in.Version)
	if err != nil {
		s.logIfUnexpected(ctx, "get", in.AgentID, "", err)
		return nil, err
	}
	return rev, nil
}

// ListAgents returns a cursor-paginated list of latest agent revisions.
func (s *Service) ListAgents(ctx context.Context, in ListAgentsInput) ([]*agent.Revision, error) {
	size, err := agent.ValidatePageLimit(in.Limit)
	if err != nil {
		return nil, err
	}
	revs, err := s.repo.ListAgents(ctx, in.AfterID, size)
	if err != nil {
		s.logIfUnexpected(ctx, "list_agents", in.AfterID, "", err)
		return nil, err
	}
	return revs, nil
}

// ListVersions returns a cursor-paginated revision history for a single agent.
func (s *Service) ListVersions(ctx context.Context, in ListVersionsInput) ([]*agent.Revision, error) {
	if err := agent.ValidateAgentID(in.AgentID); err != nil {
		return nil, err
	}
	size, err := agent.ValidatePageLimit(in.Limit)
	if err != nil {
		return nil, err
	}
	revs, err := s.repo.ListVersions(ctx, in.AgentID, in.BeforeVersion, size)
	if err != nil {
		s.logIfUnexpected(ctx, "list_versions", in.AgentID, "", err)
		return nil, err
	}
	return revs, nil
}

// ListModels returns a sorted, deduplicated copy of allowed model identifiers.
func (s *Service) ListModels(_ context.Context) []string {
	return s.models.List()
}

// SelectConfig pins a system identifier to a valid published agent revision.
func (s *Service) SelectConfig(ctx context.Context, in SelectInput) (*agent.Revision, error) {
	if err := agent.ValidateSystemName(in.System); err != nil {
		return nil, err
	}
	if err := agent.ValidateAgentID(in.AgentID); err != nil {
		return nil, err
	}
	if in.Version == 0 {
		return nil, domerr.InvalidArgument(domerr.ReasonInvalidArgument, "Choose a system and published version")
	}

	var result *agent.Revision
	err := s.repo.WithinTx(ctx, func(ctx context.Context, tx domreg.Tx) error {
		selected, err := tx.FindPublished(ctx, in.AgentID, in.Version)
		if err != nil {
			return err
		}
		if err := agent.ValidateWithModelCheck(selected.Config, s.models.Contains); err != nil {
			return err
		}
		if err := tx.Pin(ctx, in.System, in.AgentID, in.Version); err != nil {
			return err
		}
		result = selected
		return nil
	})
	if err != nil {
		result = nil
		s.logIfUnexpected(ctx, "select_config", in.AgentID, in.System, err)
		return nil, err
	}
	return result, nil
}

// Resolve fetches a published configuration by agent ID or pinned system and
// re-validates it against the current model catalog. Policy violations return
// CodeFailedPrecondition.
func (s *Service) Resolve(ctx context.Context, in ResolveInput) (*agent.Revision, error) {
	var (
		selected *agent.Revision
		err      error
	)
	switch in.Selector {
	case SelectorSystem:
		if err := agent.ValidateSystemName(in.System); err != nil {
			return nil, err
		}
		if in.Version != 0 {
			return nil, domerr.InvalidArgument(domerr.ReasonInvalidArgument, "Choose a valid pinned system")
		}
		selected, err = s.repo.ResolveSystem(ctx, in.System)
	case SelectorAgentID:
		if err := agent.ValidateAgentID(in.AgentID); err != nil {
			return nil, err
		}
		selected, err = s.repo.GetPublished(ctx, in.AgentID, in.Version)
	default:
		return nil, domerr.InvalidArgument(domerr.ReasonInvalidArgument, "Missing selector")
	}
	if err != nil {
		s.logIfUnexpected(ctx, "resolve", in.AgentID, in.System, err)
		return nil, err
	}
	if selected == nil {
		return nil, domerr.NotFound(domerr.ReasonNotFound, "Configuration not found")
	}
	if agent.ValidateWithModelCheck(selected.Config, s.models.Contains) != nil {
		return nil, domerr.FailedPrecondition(domerr.ReasonFailedPrecondition, "Publish a valid configuration with explicit model and limits")
	}
	return selected, nil
}

// Ready checks backing storage health for readiness probes.
func (s *Service) Ready(ctx context.Context) error {
	if err := s.repo.Ping(ctx); err != nil {
		s.logIfUnexpected(ctx, "ready", "", "", err)
		return err
	}
	return nil
}

func (s *Service) edit(
	ctx context.Context,
	op string,
	agentID string,
	expected uint32,
	fn func(ctx context.Context, tx domreg.Tx, head uint32) (*agent.Revision, error),
) (*agent.Revision, error) {
	var result *agent.Revision
	err := s.repo.WithinTx(ctx, func(ctx context.Context, tx domreg.Tx) error {
		head, err := tx.LockHead(ctx, agentID)
		if err != nil {
			return err
		}
		if head != expected {
			return domerr.Aborted(domerr.ReasonStaleVersion, "Stale version")
		}
		rev, err := fn(ctx, tx, head)
		if err != nil {
			return err
		}
		result = rev
		return nil
	})
	if err != nil {
		result = nil
		s.logIfUnexpected(ctx, op, agentID, "", err)
		return nil, err
	}
	return result, nil
}

func appendDraft(ctx context.Context, tx domreg.Tx, agentID string, head uint32, cfg agent.Configuration) (*agent.Revision, error) {
	if head == agent.MaxVersion {
		return nil, domerr.ResourceExhausted(domerr.ReasonVersionLimit, "Version limit reached")
	}
	if err := tx.AdvanceHead(ctx, agentID); err != nil {
		return nil, err
	}
	return tx.InsertDraft(ctx, agentID, head+1, cfg)
}

func (s *Service) logIfUnexpected(ctx context.Context, op, agentID, system string, err error) {
	if err == nil || errors.Is(err, context.Canceled) {
		return
	}
	code := domerr.CodeOf(err)
	if code != domerr.CodeInternal && code != domerr.CodeUnavailable && code != domerr.CodeDataLoss {
		return
	}
	// Never log SystemPrompt or full Configuration payloads.
	attrs := []slog.Attr{
		slog.String("op", op),
		slog.String("code", string(code)),
		slog.String("reason", domerr.ReasonOf(err)),
		slog.String("error", err.Error()),
	}
	if agentID != "" {
		attrs = append(attrs, slog.String("agent_id", agentID))
	}
	if system != "" {
		attrs = append(attrs, slog.String("system", system))
	}
	s.logger.LogAttrs(ctx, slog.LevelError, "registry operation failed", attrs...)
}
