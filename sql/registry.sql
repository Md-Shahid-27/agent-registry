-- name: CreateHead :exec
INSERT INTO agent_heads(agent_id, latest_version) VALUES ($1, 1);

-- name: LockHead :one
SELECT latest_version FROM agent_heads WHERE agent_id = $1 AND NOT archived FOR UPDATE;

-- name: AdvanceHead :exec
UPDATE agent_heads SET latest_version = latest_version + 1 WHERE agent_id = $1;

-- name: InsertDraft :one
INSERT INTO revisions(agent_id, version, config)
VALUES ($1, $2, $3)
RETURNING agent_id, version, published, config;

-- name: Publish :one
UPDATE revisions
SET published = true
WHERE agent_id = $1 AND version = $2
RETURNING agent_id, version, published, config;

-- name: GetRevisionByVersion :one
SELECT agent_id, version, published, config
FROM revisions
WHERE agent_id = sqlc.arg(agent_id) AND version = sqlc.arg(version);

-- name: GetLatestRevision :one
SELECT agent_id, version, published, config
FROM revisions
WHERE agent_id = sqlc.arg(agent_id)
ORDER BY version DESC
LIMIT 1;

-- name: GetRevisionPublishedByVersion :one
SELECT agent_id, version, published, config
FROM revisions
WHERE revisions.agent_id = sqlc.arg(agent_id) AND version = sqlc.arg(version) AND published
  AND EXISTS (SELECT FROM agent_heads h WHERE h.agent_id = revisions.agent_id AND NOT h.archived);

-- name: GetLatestPublishedRevision :one
SELECT agent_id, version, published, config
FROM revisions
WHERE revisions.agent_id = sqlc.arg(agent_id) AND published AND EXISTS (
  SELECT FROM agent_heads h WHERE h.agent_id = revisions.agent_id AND NOT h.archived
)
ORDER BY version DESC
LIMIT 1;

-- name: ListAgents :many
SELECT r.agent_id, r.version, r.published, r.config
FROM agent_heads h
JOIN revisions r
  ON h.agent_id = r.agent_id AND h.latest_version = r.version
WHERE NOT h.archived AND h.agent_id > sqlc.arg(after_id)
ORDER BY h.agent_id
LIMIT sqlc.arg(page_size);

-- name: ListVersions :many
SELECT agent_id, version, published, config
FROM revisions
WHERE agent_id = sqlc.arg(agent_id)
  AND (sqlc.arg(before_version)::bigint = 0 OR version < sqlc.arg(before_version))
ORDER BY version DESC
LIMIT sqlc.arg(page_size);

-- name: Pin :exec
INSERT INTO selections(system, agent_id, version)
VALUES ($1, $2, $3)
ON CONFLICT(system) DO UPDATE
SET agent_id = excluded.agent_id, version = excluded.version;

-- name: ResolveSystem :one
SELECT r.agent_id, r.version, r.published, r.config
FROM revisions r
JOIN selections s USING (agent_id, version)
JOIN agent_heads h ON h.agent_id = r.agent_id
WHERE s.system = $1 AND r.published AND NOT h.archived;
