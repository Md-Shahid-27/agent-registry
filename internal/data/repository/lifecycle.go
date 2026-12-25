package repository

import (
	"context"
	"time"

	"github.com/Md-Shahid-27/agent-registry/internal/data/persistence"
	domerr "github.com/Md-Shahid-27/agent-registry/internal/domain/errors"
	domreg "github.com/Md-Shahid-27/agent-registry/internal/domain/registry"
	"github.com/jackc/pgx/v5"
)

var (
	_ domreg.LifecycleRepository = (*MemoryRepository)(nil)
	_ domreg.LifecycleRepository = (*PostgresRepository)(nil)
)

func draftAction(version uint32) string {
	if version == 1 {
		return "create"
	}
	return "draft"
}

func archiveAction(archived bool) string {
	if archived {
		return "archive"
	}
	return "unarchive"
}

func (r *MemoryRepository) SetArchived(ctx context.Context, agentID string, expectedVersion uint32, archived bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	head, ok := r.heads[agentID]
	if !ok {
		return domerr.NotFound(domerr.ReasonAgentNotFound, "Agent not found")
	}
	if head != expectedVersion {
		return domerr.Aborted(domerr.ReasonStaleVersion, "Stale version")
	}
	if r.archived[agentID] != archived {
		r.archived[agentID] = archived
		r.record(newAudit(ctx, agentID, head, archiveAction(archived), ""))
	}
	return nil
}

func (r *MemoryRepository) IsArchived(ctx context.Context, agentID string) (bool, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if _, ok := r.heads[agentID]; !ok {
		return false, domerr.NotFound(domerr.ReasonAgentNotFound, "Agent not found")
	}
	return r.archived[agentID], nil
}

func newAudit(ctx context.Context, agentID string, version uint32, action, system string) domreg.AuditEvent {
	return domreg.AuditEvent{AgentID: agentID, Version: version, Action: action, System: system, Actor: domreg.Actor(ctx), CreatedAt: time.Now().UTC()}
}

// record assigns IDs under the repository lock only on commit.
func (r *MemoryRepository) record(event domreg.AuditEvent) {
	event.ID = int64(len(r.audit)) + 1
	r.audit = append(r.audit, event)
}

func (r *MemoryRepository) ListAudit(ctx context.Context, agentID string, beforeID int64, limit uint32) ([]domreg.AuditEvent, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var events []domreg.AuditEvent
	for i := len(r.audit) - 1; i >= 0 && len(events) < int(limit); i-- {
		event := r.audit[i]
		if event.AgentID == agentID && (beforeID == 0 || event.ID < beforeID) {
			events = append(events, event)
		}
	}
	return events, nil
}

func (r *PostgresRepository) SetArchived(ctx context.Context, agentID string, expectedVersion uint32, archived bool) error {
	return mapPGError(pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		q := r.queries.WithTx(tx)
		state, err := q.LockLifecycle(ctx, agentID)
		if err != nil {
			return mapPGErrorWithNotFound(err, domerr.ReasonAgentNotFound, "Agent not found")
		}
		if state.LatestVersion != int64(expectedVersion) {
			return domerr.Aborted(domerr.ReasonStaleVersion, "Stale version")
		}
		if state.Archived == archived {
			return nil
		}
		if err := q.SetArchived(ctx, persistence.SetArchivedParams{AgentID: agentID, Archived: archived}); err != nil {
			return err
		}
		return addAudit(ctx, q, agentID, expectedVersion, archiveAction(archived), "")
	}))
}

func (r *PostgresRepository) IsArchived(ctx context.Context, agentID string) (bool, error) {
	archived, err := r.queries.IsArchived(ctx, agentID)
	return archived, mapPGErrorWithNotFound(err, domerr.ReasonAgentNotFound, "Agent not found")
}

func addAudit(ctx context.Context, q *persistence.Queries, agentID string, version uint32, action, system string) error {
	return mapPGError(q.AddAudit(ctx, persistence.AddAuditParams{
		AgentID: agentID, Version: int64(version), Action: action, SystemName: system, Actor: domreg.Actor(ctx),
	}))
}

func (r *PostgresRepository) ListAudit(ctx context.Context, agentID string, beforeID int64, limit uint32) ([]domreg.AuditEvent, error) {
	rows, err := r.queries.ListAudit(ctx, persistence.ListAuditParams{AgentID: agentID, BeforeID: beforeID, PageSize: clampInt32(limit)})
	if err != nil {
		return nil, mapPGError(err)
	}
	events := make([]domreg.AuditEvent, 0, len(rows))
	for _, row := range rows {
		events = append(events, domreg.AuditEvent{ID: row.ID, AgentID: row.AgentID, Version: uint32(row.Version), Action: row.Action, System: row.SystemName, Actor: row.Actor, CreatedAt: row.CreatedAt.Time.UTC()})
	}
	return events, nil
}
