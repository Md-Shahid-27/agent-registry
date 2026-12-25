package repository

import (
	"context"
	"errors"
	"math"

	"github.com/Md-Shahid-27/agent-registry/internal/data/persistence"
	"github.com/Md-Shahid-27/agent-registry/internal/domain/agent"
	domerr "github.com/Md-Shahid-27/agent-registry/internal/domain/errors"
	domreg "github.com/Md-Shahid-27/agent-registry/internal/domain/registry"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	pgUniqueViolation    = "23505"
	pgAgentHeadsPKeyName = "agent_heads_pkey"
)

var (
	_ domreg.Repository = (*PostgresRepository)(nil)
	_ domreg.Tx         = (*postgresTx)(nil)
)

// PostgresRepository implements domreg.Repository backed by PostgreSQL and pgxpool.
type PostgresRepository struct {
	pool    *pgxpool.Pool
	queries *persistence.Queries
}

// NewPostgresRepository constructs a PostgresRepository using pool.
func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{
		pool:    pool,
		queries: persistence.New(pool),
	}
}

// WithinTx executes fn inside a PostgreSQL transaction, committing if fn returns nil
// and rolling back otherwise.
func (r *PostgresRepository) WithinTx(ctx context.Context, fn func(ctx context.Context, tx domreg.Tx) error) error {
	err := pgx.BeginFunc(ctx, r.pool, func(pgTx pgx.Tx) error {
		return fn(ctx, &postgresTx{q: r.queries.WithTx(pgTx)})
	})
	return mapPGError(err)
}

func (r *PostgresRepository) GetRevision(ctx context.Context, agentID string, version uint32) (*agent.Revision, error) {
	return findRevision(ctx, r.queries, agentID, version)
}

func (r *PostgresRepository) GetPublished(ctx context.Context, agentID string, version uint32) (*agent.Revision, error) {
	return findPublished(ctx, r.queries, agentID, version)
}

func (r *PostgresRepository) ResolveSystem(ctx context.Context, system string) (*agent.Revision, error) {
	return resolveSystem(ctx, r.queries, system)
}

func (r *PostgresRepository) ListAgents(ctx context.Context, afterID string, limit uint32) ([]*agent.Revision, error) {
	rows, err := r.queries.ListAgents(ctx, persistence.ListAgentsParams{
		AfterID:  afterID,
		PageSize: clampInt32(limit),
	})
	if err != nil {
		return nil, mapPGError(err)
	}
	return toDomainRevisions(rows)
}

func (r *PostgresRepository) ListVersions(ctx context.Context, agentID string, beforeVersion uint32, limit uint32) ([]*agent.Revision, error) {
	rows, err := r.queries.ListVersions(ctx, persistence.ListVersionsParams{
		AgentID:       agentID,
		BeforeVersion: int64(beforeVersion),
		PageSize:      clampInt32(limit),
	})
	if err != nil {
		return nil, mapPGError(err)
	}
	return toDomainRevisions(rows)
}

func (r *PostgresRepository) Ping(ctx context.Context) error {
	if err := r.pool.Ping(ctx); err != nil {
		return mapPGError(err)
	}
	return nil
}

type postgresTx struct {
	q *persistence.Queries
}

func (tx *postgresTx) CreateHead(ctx context.Context, agentID string) error {
	return mapPGError(tx.q.CreateHead(ctx, agentID))
}

func (tx *postgresTx) LockHead(ctx context.Context, agentID string) (uint32, error) {
	latest, err := tx.q.LockHead(ctx, agentID)
	if err != nil {
		return 0, mapPGErrorWithNotFound(err, domerr.ReasonAgentNotFound, "Agent not found")
	}
	if latest < 1 || latest > int64(agent.MaxVersion) {
		return 0, domerr.DataLoss(domerr.ReasonDataCorrupt, "Invalid stored agent version")
	}
	return uint32(latest), nil
}

func (tx *postgresTx) AdvanceHead(ctx context.Context, agentID string) error {
	return mapPGError(tx.q.AdvanceHead(ctx, agentID))
}

func (tx *postgresTx) InsertDraft(ctx context.Context, agentID string, version uint32, cfg agent.Configuration) (*agent.Revision, error) {
	raw, err := MarshalConfig(cfg)
	if err != nil {
		return nil, err
	}
	row, err := tx.q.InsertDraft(ctx, persistence.InsertDraftParams{
		AgentID: agentID,
		Version: int64(version),
		Config:  raw,
	})
	if err != nil {
		return nil, mapPGError(err)
	}
	if err := addAudit(ctx, tx.q, agentID, version, draftAction(version), ""); err != nil {
		return nil, err
	}
	return toDomainRevision(row)
}

func (tx *postgresTx) Publish(ctx context.Context, agentID string, version uint32) (*agent.Revision, error) {
	row, err := tx.q.Publish(ctx, persistence.PublishParams{
		AgentID: agentID,
		Version: int64(version),
	})
	if err != nil {
		return nil, mapPGError(err)
	}
	if err := addAudit(ctx, tx.q, agentID, version, "publish", ""); err != nil {
		return nil, err
	}
	return toDomainRevision(row)
}

func (tx *postgresTx) FindRevision(ctx context.Context, agentID string, version uint32) (*agent.Revision, error) {
	return findRevision(ctx, tx.q, agentID, version)
}

func (tx *postgresTx) FindPublished(ctx context.Context, agentID string, version uint32) (*agent.Revision, error) {
	return findPublished(ctx, tx.q, agentID, version)
}

func (tx *postgresTx) Pin(ctx context.Context, system string, agentID string, version uint32) error {
	// Serialize selection with archiving even after FindPublished succeeds.
	if _, err := tx.LockHead(ctx, agentID); err != nil {
		return err
	}
	if err := tx.q.Pin(ctx, persistence.PinParams{
		System:  system,
		AgentID: agentID,
		Version: int64(version),
	}); err != nil {
		return mapPGError(err)
	}
	return addAudit(ctx, tx.q, agentID, version, "select", system)
}

func (tx *postgresTx) ResolveSystem(ctx context.Context, system string) (*agent.Revision, error) {
	return resolveSystem(ctx, tx.q, system)
}

func findRevision(ctx context.Context, q *persistence.Queries, agentID string, version uint32) (*agent.Revision, error) {
	var (
		row persistence.Revision
		err error
	)
	if version > 0 {
		row, err = q.GetRevisionByVersion(ctx, persistence.GetRevisionByVersionParams{
			AgentID: agentID,
			Version: int64(version),
		})
	} else {
		row, err = q.GetLatestRevision(ctx, agentID)
	}
	if err != nil {
		return nil, mapPGError(err)
	}
	return toDomainRevision(row)
}

func findPublished(ctx context.Context, q *persistence.Queries, agentID string, version uint32) (*agent.Revision, error) {
	var (
		row persistence.Revision
		err error
	)
	if version > 0 {
		row, err = q.GetRevisionPublishedByVersion(ctx, persistence.GetRevisionPublishedByVersionParams{
			AgentID: agentID,
			Version: int64(version),
		})
	} else {
		row, err = q.GetLatestPublishedRevision(ctx, agentID)
	}
	if err != nil {
		return nil, mapPGError(err)
	}
	return toDomainRevision(row)
}

func resolveSystem(ctx context.Context, q *persistence.Queries, system string) (*agent.Revision, error) {
	row, err := q.ResolveSystem(ctx, system)
	if err != nil {
		return nil, mapPGError(err)
	}
	return toDomainRevision(row)
}

func toDomainRevisions(rows []persistence.Revision) ([]*agent.Revision, error) {
	out := make([]*agent.Revision, len(rows))
	for i, row := range rows {
		rev, err := toDomainRevision(row)
		if err != nil {
			return nil, err
		}
		out[i] = rev
	}
	return out, nil
}

func clampInt32(v uint32) int32 {
	if v > math.MaxInt32 {
		return math.MaxInt32
	}
	return int32(v)
}

func mapPGError(err error) error {
	return mapPGErrorWithNotFound(err, domerr.ReasonNotFound, "Configuration not found")
}

func mapPGErrorWithNotFound(err error, notFoundReason, notFoundMsg string) error {
	if err == nil {
		return nil
	}
	var domErr *domerr.Error
	if errors.As(err, &domErr) {
		return err
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return domerr.NotFound(notFoundReason, notFoundMsg)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation {
		if pgErr.ConstraintName == pgAgentHeadsPKeyName {
			return domerr.AlreadyExists(domerr.ReasonAgentExists, "Agent already exists")
		}
		return domerr.Aborted(domerr.ReasonStaleVersion, "Concurrent modification conflict")
	}
	return domerr.Wrap(domerr.CodeUnavailable, domerr.ReasonStorageUnavailable, "Registry storage unavailable", err)
}
