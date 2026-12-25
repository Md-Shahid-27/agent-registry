-- Non-destructive hardening migration for agent-registry.
-- Keep migrations/001_registry.sql unchanged for existing deployments.

-- Cover the foreign key selections(agent_id, version) -> revisions(agent_id, version)
-- and accelerate reverse lookups (e.g. checking which systems pin a revision).
CREATE INDEX IF NOT EXISTS selections_agent_version_idx
    ON selections(agent_id, version);

-- Collation alignment note (ADR-005):
--   agent_heads.agent_id and revisions.agent_id use COLLATE "C", while
--   selections.system and selections.agent_id inherit the database default
--   collation from 001_registry.sql.
--   Changing column collation on existing tables via ALTER TABLE ... TYPE text
--   COLLATE "C" requires rewriting the table and rebuilding the primary key,
--   foreign key, and secondary indexes under an ACCESS EXCLUSIVE lock.
--   Therefore this migration intentionally avoids a destructive table rewrite.
--   To audit whether an existing database uses a non-C collation on selections:
--     SELECT a.attname, c.collname
--     FROM pg_attribute a
--     LEFT JOIN pg_collation c ON c.oid = a.attcollation
--     WHERE a.attrelid = 'selections'::regclass
--       AND a.attname IN ('system', 'agent_id');
--   If alignment is required, schedule a maintenance window to recreate/alter
--   selections.agent_id (and optionally selections.system) to COLLATE "C" and
--   re-verify the foreign key constraint against revisions(agent_id, version).
