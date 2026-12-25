CREATE TABLE agent_heads (
    agent_id text COLLATE "C" PRIMARY KEY,
    latest_version bigint NOT NULL CHECK (latest_version BETWEEN 1 AND 4294967295)
);

CREATE TABLE revisions (
    agent_id text COLLATE "C" NOT NULL REFERENCES agent_heads(agent_id),
    version bigint NOT NULL CHECK (version BETWEEN 1 AND 4294967295),
    published boolean NOT NULL DEFAULT false,
    config bytea NOT NULL,
    PRIMARY KEY (agent_id, version)
);

CREATE INDEX published_versions ON revisions(agent_id, version DESC) WHERE published;

CREATE TABLE selections (
    system text PRIMARY KEY,
    agent_id text NOT NULL,
    version bigint NOT NULL,
    FOREIGN KEY (agent_id, version) REFERENCES revisions(agent_id, version)
);
