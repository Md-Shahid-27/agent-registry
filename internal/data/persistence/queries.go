// Hand-written sqlc-equivalent matching sql/registry.sql (using pgx/v5).
// Keep every query and parameter signature synchronized with sql/registry.sql.

package persistence

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// DBTX abstracts *pgxpool.Pool, *pgx.Conn, and pgx.Tx.
type DBTX interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

// AgentHead mirrors the agent_heads table.
type AgentHead struct {
	AgentID       string
	LatestVersion int64
}

// Revision mirrors the revisions table.
type Revision struct {
	AgentID   string
	Version   int64
	Published bool
	Config    []byte
}

// Selection mirrors the selections table.
type Selection struct {
	System  string
	AgentID string
	Version int64
}

// New constructs a Queries instance bound to db.
func New(db DBTX) *Queries {
	return &Queries{db: db}
}

// Queries executes the registry SQL statements defined in sql/registry.sql.
type Queries struct {
	db DBTX
}

// WithTx returns a new Queries bound to the given transaction.
func (q *Queries) WithTx(tx pgx.Tx) *Queries {
	return &Queries{db: tx}
}

const createHead = `-- name: CreateHead :exec
INSERT INTO agent_heads(agent_id, latest_version) VALUES ($1, 1)
`

func (q *Queries) CreateHead(ctx context.Context, agentID string) error {
	_, err := q.db.Exec(ctx, createHead, agentID)
	return err
}

const lockHead = `-- name: LockHead :one
SELECT latest_version FROM agent_heads WHERE agent_id = $1 FOR UPDATE
`

func (q *Queries) LockHead(ctx context.Context, agentID string) (int64, error) {
	row := q.db.QueryRow(ctx, lockHead, agentID)
	var latestVersion int64
	err := row.Scan(&latestVersion)
	return latestVersion, err
}

const advanceHead = `-- name: AdvanceHead :exec
UPDATE agent_heads SET latest_version = latest_version + 1 WHERE agent_id = $1
`

func (q *Queries) AdvanceHead(ctx context.Context, agentID string) error {
	_, err := q.db.Exec(ctx, advanceHead, agentID)
	return err
}

const insertDraft = `-- name: InsertDraft :one
INSERT INTO revisions(agent_id, version, config)
VALUES ($1, $2, $3)
RETURNING agent_id, version, published, config
`

type InsertDraftParams struct {
	AgentID string
	Version int64
	Config  []byte
}

func (q *Queries) InsertDraft(ctx context.Context, arg InsertDraftParams) (Revision, error) {
	row := q.db.QueryRow(ctx, insertDraft, arg.AgentID, arg.Version, arg.Config)
	return scanRevision(row)
}

const publish = `-- name: Publish :one
UPDATE revisions
SET published = true
WHERE agent_id = $1 AND version = $2
RETURNING agent_id, version, published, config
`

type PublishParams struct {
	AgentID string
	Version int64
}

func (q *Queries) Publish(ctx context.Context, arg PublishParams) (Revision, error) {
	row := q.db.QueryRow(ctx, publish, arg.AgentID, arg.Version)
	return scanRevision(row)
}

const getRevisionByVersion = `-- name: GetRevisionByVersion :one
SELECT agent_id, version, published, config
FROM revisions
WHERE agent_id = $1 AND version = $2
`

type GetRevisionByVersionParams struct {
	AgentID string
	Version int64
}

func (q *Queries) GetRevisionByVersion(ctx context.Context, arg GetRevisionByVersionParams) (Revision, error) {
	row := q.db.QueryRow(ctx, getRevisionByVersion, arg.AgentID, arg.Version)
	return scanRevision(row)
}

const getLatestRevision = `-- name: GetLatestRevision :one
SELECT agent_id, version, published, config
FROM revisions
WHERE agent_id = $1
ORDER BY version DESC
LIMIT 1
`

func (q *Queries) GetLatestRevision(ctx context.Context, agentID string) (Revision, error) {
	row := q.db.QueryRow(ctx, getLatestRevision, agentID)
	return scanRevision(row)
}

const getRevisionPublishedByVersion = `-- name: GetRevisionPublishedByVersion :one
SELECT agent_id, version, published, config
FROM revisions
WHERE agent_id = $1 AND version = $2 AND published
`

type GetRevisionPublishedByVersionParams struct {
	AgentID string
	Version int64
}

func (q *Queries) GetRevisionPublishedByVersion(ctx context.Context, arg GetRevisionPublishedByVersionParams) (Revision, error) {
	row := q.db.QueryRow(ctx, getRevisionPublishedByVersion, arg.AgentID, arg.Version)
	return scanRevision(row)
}

const getLatestPublishedRevision = `-- name: GetLatestPublishedRevision :one
SELECT agent_id, version, published, config
FROM revisions
WHERE agent_id = $1 AND published
ORDER BY version DESC
LIMIT 1
`

func (q *Queries) GetLatestPublishedRevision(ctx context.Context, agentID string) (Revision, error) {
	row := q.db.QueryRow(ctx, getLatestPublishedRevision, agentID)
	return scanRevision(row)
}

const listAgents = `-- name: ListAgents :many
SELECT r.agent_id, r.version, r.published, r.config
FROM agent_heads h
JOIN revisions r
  ON h.agent_id = r.agent_id AND h.latest_version = r.version
WHERE h.agent_id > $1
ORDER BY h.agent_id
LIMIT $2
`

type ListAgentsParams struct {
	AfterID  string
	PageSize int32
}

func (q *Queries) ListAgents(ctx context.Context, arg ListAgentsParams) ([]Revision, error) {
	rows, err := q.db.Query(ctx, listAgents, arg.AfterID, arg.PageSize)
	if err != nil {
		return nil, err
	}
	return scanRevisions(rows)
}

const listVersions = `-- name: ListVersions :many
SELECT agent_id, version, published, config
FROM revisions
WHERE agent_id = $1
  AND ($2::bigint = 0 OR version < $2)
ORDER BY version DESC
LIMIT $3
`

type ListVersionsParams struct {
	AgentID       string
	BeforeVersion int64
	PageSize      int32
}

func (q *Queries) ListVersions(ctx context.Context, arg ListVersionsParams) ([]Revision, error) {
	rows, err := q.db.Query(ctx, listVersions, arg.AgentID, arg.BeforeVersion, arg.PageSize)
	if err != nil {
		return nil, err
	}
	return scanRevisions(rows)
}

const pin = `-- name: Pin :exec
INSERT INTO selections(system, agent_id, version)
VALUES ($1, $2, $3)
ON CONFLICT(system) DO UPDATE
SET agent_id = excluded.agent_id, version = excluded.version
`

type PinParams struct {
	System  string
	AgentID string
	Version int64
}

func (q *Queries) Pin(ctx context.Context, arg PinParams) error {
	_, err := q.db.Exec(ctx, pin, arg.System, arg.AgentID, arg.Version)
	return err
}

const resolveSystem = `-- name: ResolveSystem :one
SELECT r.agent_id, r.version, r.published, r.config
FROM revisions r
JOIN selections s USING (agent_id, version)
WHERE s.system = $1 AND r.published
`

func (q *Queries) ResolveSystem(ctx context.Context, system string) (Revision, error) {
	row := q.db.QueryRow(ctx, resolveSystem, system)
	return scanRevision(row)
}

func scanRevision(row pgx.Row) (Revision, error) {
	var r Revision
	err := row.Scan(&r.AgentID, &r.Version, &r.Published, &r.Config)
	return r, err
}

func scanRevisions(rows pgx.Rows) ([]Revision, error) {
	defer rows.Close()
	var items []Revision
	for rows.Next() {
		r, err := scanRevision(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}
