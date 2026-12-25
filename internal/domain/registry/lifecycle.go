package registry

import (
	"context"
	"time"
)

// LifecycleRepository exposes agent state independently of immutable revisions.
type LifecycleRepository interface {
	SetArchived(ctx context.Context, agentID string, expectedVersion uint32, archived bool) error
	IsArchived(ctx context.Context, agentID string) (bool, error)
	ListAudit(ctx context.Context, agentID string, beforeID int64, limit uint32) ([]AuditEvent, error)
}

// AuditEvent records committed changes without prompts, tool arguments or credentials.
type AuditEvent struct {
	ID        int64
	AgentID   string
	Version   uint32
	Action    string
	System    string
	Actor     string
	CreatedAt time.Time
}

type actorKey struct{}

// WithActor carries an authenticated role from the transport to storage.
func WithActor(ctx context.Context, actor string) context.Context {
	return context.WithValue(ctx, actorKey{}, actor)
}

// Actor returns the authenticated role, defaulting to the private local socket.
func Actor(ctx context.Context) string {
	if actor, ok := ctx.Value(actorKey{}).(string); ok && actor != "" {
		return actor
	}
	return "local"
}
