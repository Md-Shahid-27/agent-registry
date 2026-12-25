-- name: LockLifecycle :one
SELECT latest_version, archived FROM agent_heads WHERE agent_id = $1 FOR UPDATE;

-- name: IsArchived :one
SELECT archived FROM agent_heads WHERE agent_id = $1;

-- name: SetArchived :exec
UPDATE agent_heads SET archived = $2 WHERE agent_id = $1;

-- name: AddAudit :exec
INSERT INTO registry_audit(agent_id, version, action, system_name, actor)
VALUES ($1, $2, $3, $4, $5);

-- name: ListAudit :many
SELECT id, agent_id, version, action, system_name, actor, created_at
FROM registry_audit
WHERE agent_id = sqlc.arg(agent_id)
  AND (sqlc.arg(before_id)::bigint = 0 OR id < sqlc.arg(before_id))
ORDER BY id DESC
LIMIT sqlc.arg(page_size);
