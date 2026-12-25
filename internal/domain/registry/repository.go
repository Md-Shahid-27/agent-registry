// Package registry defines storage and model-catalog interfaces owned by the
// domain layer. Implementations live under internal/data/.
package registry

import (
	"context"

	"github.com/Md-Shahid-27/agent-registry/internal/domain/agent"
)

// ModelCatalog provides read-safe access to the allowed model identifier set.
type ModelCatalog interface {
	// List returns a sorted, deduplicated copy of allowed model identifiers.
	// An empty slice indicates no allow-list restriction is configured.
	List() []string
	// Contains reports whether model is permitted by the catalog.
	Contains(model string) bool
}

// Tx represents an atomic storage transaction scoped to repository operations.
// Implementations own row locking (e.g., SELECT ... FOR UPDATE) and rollback.
type Tx interface {
	CreateHead(ctx context.Context, agentID string) error
	LockHead(ctx context.Context, agentID string) (uint32, error)
	AdvanceHead(ctx context.Context, agentID string) error
	InsertDraft(ctx context.Context, agentID string, version uint32, cfg agent.Configuration) (*agent.Revision, error)
	Publish(ctx context.Context, agentID string, version uint32) (*agent.Revision, error)
	// FindRevision returns the exact version if version > 0, otherwise the latest revision.
	FindRevision(ctx context.Context, agentID string, version uint32) (*agent.Revision, error)
	// FindPublished returns the exact published version if version > 0, otherwise the latest published revision.
	FindPublished(ctx context.Context, agentID string, version uint32) (*agent.Revision, error)
	Pin(ctx context.Context, system string, agentID string, version uint32) error
	ResolveSystem(ctx context.Context, system string) (*agent.Revision, error)
}

// Repository abstracts durable storage for agent revisions and system pins.
type Repository interface {
	WithinTx(ctx context.Context, fn func(ctx context.Context, tx Tx) error) error
	GetRevision(ctx context.Context, agentID string, version uint32) (*agent.Revision, error)
	GetPublished(ctx context.Context, agentID string, version uint32) (*agent.Revision, error)
	ResolveSystem(ctx context.Context, system string) (*agent.Revision, error)
	ListAgents(ctx context.Context, afterID string, limit uint32) ([]*agent.Revision, error)
	ListVersions(ctx context.Context, agentID string, beforeVersion uint32, limit uint32) ([]*agent.Revision, error)
	Ping(ctx context.Context) error
}
