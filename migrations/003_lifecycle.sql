-- Archive state is independent of versioned content and existing system pins.
ALTER TABLE agent_heads ADD COLUMN archived boolean NOT NULL DEFAULT false;

CREATE TABLE registry_audit (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    agent_id text COLLATE "C" NOT NULL,
    version bigint NOT NULL,
    action text NOT NULL,
    system_name text NOT NULL DEFAULT '',
    actor text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    FOREIGN KEY (agent_id, version) REFERENCES revisions(agent_id, version)
);

CREATE INDEX registry_audit_agent_id_idx ON registry_audit(agent_id, id DESC);
