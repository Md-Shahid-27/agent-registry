-- Additive migration for Agent Registry v2 tables (GORM + Postgres).
-- Leaves legacy tables (agent_heads, revisions, selections, registry_audit) untouched.
-- Never drops or modifies existing data.
-- Note: registry_audit is intentionally NOT altered here pending schema confirmation.

CREATE TABLE IF NOT EXISTS brains (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name            text NOT NULL,
    provider        text NOT NULL,
    model_name      text NOT NULL,
    curl_template   text NOT NULL,
    endpoint_url    text NOT NULL,
    http_method     text NOT NULL DEFAULT 'POST',
    headers_json    jsonb NOT NULL DEFAULT '{}'::jsonb,
    auth_key_ref    text NOT NULL DEFAULT '',
    default_params  jsonb NOT NULL DEFAULT '{}'::jsonb,
    timeout_seconds int NOT NULL DEFAULT 60 CHECK (timeout_seconds > 0),
    discarded       char(1) NOT NULL DEFAULT 'N' CHECK (discarded IN ('Y', 'N')),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS agent_configs (
    id                    uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name                  text NOT NULL DEFAULT '',
    system_instruction    text NOT NULL,
    temperature           double precision CHECK (temperature BETWEEN 0 AND 2),
    top_p                 double precision CHECK (top_p BETWEEN 0 AND 1),
    frequency_penalty     double precision CHECK (frequency_penalty BETWEEN -2 AND 2),
    presence_penalty      double precision CHECK (presence_penalty BETWEEN -2 AND 2),
    seed                  int,
    max_completion_tokens int NOT NULL DEFAULT 2048 CHECK (max_completion_tokens > 0),
    max_steps             int NOT NULL DEFAULT 10 CHECK (max_steps > 0),
    max_tool_calls        int CHECK (max_tool_calls >= 0),
    timeout_seconds       int NOT NULL DEFAULT 110 CHECK (timeout_seconds > 0),
    max_task_chars        int NOT NULL DEFAULT 8000 CHECK (max_task_chars > 0),
    tool_output_chars     int NOT NULL DEFAULT 12000 CHECK (tool_output_chars > 0),
    disable_sandbox       boolean NOT NULL DEFAULT false,
    tools_json            jsonb NOT NULL DEFAULT '[]'::jsonb,
    discarded             char(1) NOT NULL DEFAULT 'N' CHECK (discarded IN ('Y', 'N')),
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS agents (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name               text NOT NULL,
    description        text NOT NULL DEFAULT '',
    brain_id           uuid NOT NULL REFERENCES brains(id),
    config_id          uuid NOT NULL REFERENCES agent_configs(id),
    current_version_id uuid,
    discarded          char(1) NOT NULL DEFAULT 'N' CHECK (discarded IN ('Y', 'N')),
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS agent_drafts (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    agent_id    uuid NOT NULL REFERENCES agents(id),
    brain_id    uuid NOT NULL REFERENCES brains(id),
    config_id   uuid NOT NULL REFERENCES agent_configs(id),
    description text NOT NULL DEFAULT '',
    revision_no int NOT NULL DEFAULT 1 CHECK (revision_no > 0),
    status      text NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT', 'READY', 'PUBLISHED')),
    created_by  text NOT NULL DEFAULT '',
    discarded   char(1) NOT NULL DEFAULT 'N' CHECK (discarded IN ('Y', 'N')),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS agent_versions (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    agent_id        uuid NOT NULL REFERENCES agents(id),
    version_number  int NOT NULL CHECK (version_number > 0),
    source_draft_id uuid REFERENCES agent_drafts(id),
    brain_id        uuid NOT NULL REFERENCES brains(id),
    config_id       uuid NOT NULL REFERENCES agent_configs(id),
    description     text NOT NULL DEFAULT '',
    release_notes   text NOT NULL DEFAULT '',
    snapshot        jsonb NOT NULL DEFAULT '{}'::jsonb,
    status          text NOT NULL DEFAULT 'PUBLISHED' CHECK (status IN ('PUBLISHED', 'DEPRECATED')),
    published_by    text NOT NULL DEFAULT '',
    published_at    timestamptz NOT NULL DEFAULT now(),
    discarded       char(1) NOT NULL DEFAULT 'N' CHECK (discarded IN ('Y', 'N')),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (agent_id, version_number)
);

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM pg_constraint
        WHERE conname = 'agents_current_version_fk'
          AND conrelid = 'agents'::regclass
    ) THEN
        ALTER TABLE agents
            ADD CONSTRAINT agents_current_version_fk
            FOREIGN KEY (current_version_id) REFERENCES agent_versions(id);
    END IF;
END $$;

CREATE TABLE IF NOT EXISTS agent_guardrails (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    agent_id    uuid NOT NULL REFERENCES agents(id),
    name        text NOT NULL,
    rule_type   text NOT NULL CHECK (rule_type IN ('INPUT', 'OUTPUT', 'TOOL', 'PII', 'RATE_LIMIT', 'CUSTOM')),
    action      text NOT NULL DEFAULT 'BLOCK' CHECK (action IN ('BLOCK', 'WARN', 'REDACT', 'ALLOW')),
    rule_config jsonb NOT NULL DEFAULT '{}'::jsonb,
    priority    int NOT NULL DEFAULT 100,
    enabled     boolean NOT NULL DEFAULT true,
    discarded   char(1) NOT NULL DEFAULT 'N' CHECK (discarded IN ('Y', 'N')),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS agent_testcases (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    agent_id        uuid NOT NULL REFERENCES agents(id),
    name            text NOT NULL,
    description     text NOT NULL DEFAULT '',
    input_prompt    text NOT NULL,
    expected_output text,
    assertion_type  text NOT NULL DEFAULT 'CONTAINS'
                    CHECK (assertion_type IN ('EXACT', 'CONTAINS', 'REGEX', 'JSON_SCHEMA', 'LLM_JUDGE')),
    expected_tools  jsonb NOT NULL DEFAULT '[]'::jsonb,
    tags            jsonb NOT NULL DEFAULT '[]'::jsonb,
    discarded       char(1) NOT NULL DEFAULT 'N' CHECK (discarded IN ('Y', 'N')),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS agent_scenarios (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    agent_id         uuid NOT NULL REFERENCES agents(id),
    name             text NOT NULL,
    description      text NOT NULL DEFAULT '',
    dataset_type     text NOT NULL DEFAULT 'REGRESSION'
                     CHECK (dataset_type IN ('SMOKE', 'REGRESSION', 'ADVERSARIAL', 'BENCHMARK', 'CUSTOM')),
    dataset_metadata jsonb NOT NULL DEFAULT '{}'::jsonb,
    discarded        char(1) NOT NULL DEFAULT 'N' CHECK (discarded IN ('Y', 'N')),
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS agent_testcase_scenarios (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    testcase_id uuid NOT NULL REFERENCES agent_testcases(id),
    scenario_id uuid NOT NULL REFERENCES agent_scenarios(id),
    sort_order  int NOT NULL DEFAULT 0,
    weight      double precision NOT NULL DEFAULT 1.0 CHECK (weight > 0),
    discarded   char(1) NOT NULL DEFAULT 'N' CHECK (discarded IN ('Y', 'N')),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS agent_conversations (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    agent_id         uuid NOT NULL REFERENCES agents(id),
    agent_version_id uuid NOT NULL REFERENCES agent_versions(id),
    channel          text NOT NULL DEFAULT 'CHAT' CHECK (channel IN ('CHAT', 'VOICE')),
    user_ref         text NOT NULL DEFAULT '',
    status           text NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE', 'COMPLETED', 'FAILED')),
    ended_at         timestamptz,
    discarded        char(1) NOT NULL DEFAULT 'N' CHECK (discarded IN ('Y', 'N')),
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS agent_messages (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    conversation_id uuid NOT NULL REFERENCES agent_conversations(id),
    seq             int NOT NULL CHECK (seq > 0),
    role            text NOT NULL CHECK (role IN ('USER', 'ASSISTANT', 'TOOL')),
    content         text NOT NULL DEFAULT '',
    tool_data       jsonb NOT NULL DEFAULT '{}'::jsonb,
    discarded       char(1) NOT NULL DEFAULT 'N' CHECK (discarded IN ('Y', 'N')),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (conversation_id, seq)
);

CREATE TABLE IF NOT EXISTS registry_v2_audit (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    entity_type text NOT NULL,
    entity_id   uuid NOT NULL,
    agent_id    uuid,
    action      text NOT NULL,
    actor       text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT clock_timestamp()
);

-- Partial unique indexes (allow reusing names / mappings after discarded = 'Y')
CREATE UNIQUE INDEX IF NOT EXISTS uq_brains_name_active
    ON brains(name) WHERE discarded = 'N';
CREATE UNIQUE INDEX IF NOT EXISTS uq_agents_name_active
    ON agents(name) WHERE discarded = 'N';
CREATE UNIQUE INDEX IF NOT EXISTS uq_scenarios_agent_name_active
    ON agent_scenarios(agent_id, name) WHERE discarded = 'N';
CREATE UNIQUE INDEX IF NOT EXISTS uq_tc_scen_pair_active
    ON agent_testcase_scenarios(testcase_id, scenario_id) WHERE discarded = 'N';

-- Active-row lookup & in-use check indexes (brains(id) and agent_configs(id) intentionally skipped)
CREATE INDEX IF NOT EXISTS idx_agents_brain_active
    ON agents(brain_id) WHERE discarded = 'N';
CREATE INDEX IF NOT EXISTS idx_agents_config_active
    ON agents(config_id) WHERE discarded = 'N';
CREATE INDEX IF NOT EXISTS idx_drafts_agent_active
    ON agent_drafts(agent_id, updated_at DESC) WHERE discarded = 'N';
CREATE INDEX IF NOT EXISTS idx_drafts_brain_active
    ON agent_drafts(brain_id) WHERE discarded = 'N';
CREATE INDEX IF NOT EXISTS idx_drafts_config_active
    ON agent_drafts(config_id) WHERE discarded = 'N';
CREATE INDEX IF NOT EXISTS idx_versions_agent_active
    ON agent_versions(agent_id, version_number DESC) WHERE discarded = 'N';
CREATE INDEX IF NOT EXISTS idx_guardrails_agent_active
    ON agent_guardrails(agent_id, priority) WHERE discarded = 'N' AND enabled = true;
CREATE INDEX IF NOT EXISTS idx_testcases_agent_active
    ON agent_testcases(agent_id) WHERE discarded = 'N';
CREATE INDEX IF NOT EXISTS idx_scenarios_agent_active
    ON agent_scenarios(agent_id) WHERE discarded = 'N';
CREATE INDEX IF NOT EXISTS idx_tc_scen_scenario_active
    ON agent_testcase_scenarios(scenario_id, sort_order) WHERE discarded = 'N';
CREATE INDEX IF NOT EXISTS idx_conversations_agent_active
    ON agent_conversations(agent_id, created_at DESC) WHERE discarded = 'N';
CREATE INDEX IF NOT EXISTS idx_v2_audit_entity
    ON registry_v2_audit(entity_type, entity_id, id DESC);
