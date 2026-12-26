-- Agent Registry v2 Target Schema (PostgreSQL 13+; gen_random_uuid() is built in)
-- Fixes applied:
--   1. agent_versions.snapshot jsonb freezes brain, config, and enabled guardrails at publish.
--   2. Partial unique indexes WHERE discarded = 'N' replace UNIQUE on names & testcase/scenario pairs.
--      UNIQUE(agent_id, version_number) and UNIQUE(conversation_id, seq) are kept.
--   3. No redundant indexes on brains(id) or agent_configs(id) (already covered by PRIMARY KEY).
--   4. Soft-delete via discarded char(1) NOT NULL DEFAULT 'N' CHECK (discarded IN ('Y', 'N')).
--   5. Never store raw API keys in brains.curl_template or brains.headers_json.

-- 1. BRAINS (LLM / model endpoint definitions)
CREATE TABLE brains (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name            text NOT NULL,
    provider        text NOT NULL,                -- openai, anthropic, google, custom
    model_name      text NOT NULL,                -- e.g. gpt-4o, gemini-2.5-pro
    curl_template   text NOT NULL,                -- request template (use $API_KEY placeholder only)
    endpoint_url    text NOT NULL,
    http_method     text NOT NULL DEFAULT 'POST',
    headers_json    jsonb NOT NULL DEFAULT '{}'::jsonb,
    auth_key_ref    text NOT NULL DEFAULT '',     -- env var / secret manager key name (never raw secret)
    default_params  jsonb NOT NULL DEFAULT '{}'::jsonb,
    timeout_seconds int NOT NULL DEFAULT 60 CHECK (timeout_seconds > 0),
    discarded       char(1) NOT NULL DEFAULT 'N' CHECK (discarded IN ('Y', 'N')),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);

-- 2. AGENT_CONFIGS (system instruction & execution limits)
CREATE TABLE agent_configs (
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

-- 3. AGENTS (main agent entity; brain_id, config_id, current_version_id change only at create/publish)
CREATE TABLE agents (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name               text NOT NULL,
    description        text NOT NULL DEFAULT '',
    brain_id           uuid NOT NULL REFERENCES brains(id),
    config_id          uuid NOT NULL REFERENCES agent_configs(id),
    current_version_id uuid,                      -- FK added after agent_versions exists
    discarded          char(1) NOT NULL DEFAULT 'N' CHECK (discarded IN ('Y', 'N')),
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now()
);

-- 4. AGENT_DRAFTS (editable working drafts; revision_no enforces optimistic locking)
CREATE TABLE agent_drafts (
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

-- 5. AGENT_VERSIONS (immutable published snapshots)
CREATE TABLE agent_versions (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    agent_id        uuid NOT NULL REFERENCES agents(id),
    version_number  int NOT NULL CHECK (version_number > 0),
    source_draft_id uuid REFERENCES agent_drafts(id),
    brain_id        uuid NOT NULL REFERENCES brains(id),
    config_id       uuid NOT NULL REFERENCES agent_configs(id),
    description     text NOT NULL DEFAULT '',
    release_notes   text NOT NULL DEFAULT '',
    snapshot        jsonb NOT NULL DEFAULT '{}'::jsonb, -- frozen {brain, config, guardrails} written at publish
    status          text NOT NULL DEFAULT 'PUBLISHED' CHECK (status IN ('PUBLISHED', 'DEPRECATED')),
    published_by    text NOT NULL DEFAULT '',
    published_at    timestamptz NOT NULL DEFAULT now(),
    discarded       char(1) NOT NULL DEFAULT 'N' CHECK (discarded IN ('Y', 'N')),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (agent_id, version_number)
);

ALTER TABLE agents
    ADD CONSTRAINT agents_current_version_fk
    FOREIGN KEY (current_version_id) REFERENCES agent_versions(id);

-- 6. AGENT_GUARDRAILS (safety / policy rules)
CREATE TABLE agent_guardrails (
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

-- 7. AGENT_TESTCASES (individual evaluation test cases)
CREATE TABLE agent_testcases (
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

-- 8. AGENT_SCENARIOS (evaluation datasets)
CREATE TABLE agent_scenarios (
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

-- 9. AGENT_TESTCASE_SCENARIOS (many-to-many map between testcases and scenarios of the same agent)
CREATE TABLE agent_testcase_scenarios (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    testcase_id uuid NOT NULL REFERENCES agent_testcases(id),
    scenario_id uuid NOT NULL REFERENCES agent_scenarios(id),
    sort_order  int NOT NULL DEFAULT 0,
    weight      double precision NOT NULL DEFAULT 1.0 CHECK (weight > 0),
    discarded   char(1) NOT NULL DEFAULT 'N' CHECK (discarded IN ('Y', 'N')),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

-- 10. AGENT_CONVERSATIONS (pinned to agent_version_id at creation; never changes)
CREATE TABLE agent_conversations (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    agent_id         uuid NOT NULL REFERENCES agents(id),
    agent_version_id uuid NOT NULL REFERENCES agent_versions(id),
    channel          text NOT NULL DEFAULT 'CHAT' CHECK (channel IN ('CHAT', 'VOICE')),
    user_ref         text NOT NULL DEFAULT '',   -- internal user ID, not phone or account no.
    status           text NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE', 'COMPLETED', 'FAILED')),
    ended_at         timestamptz,
    discarded        char(1) NOT NULL DEFAULT 'N' CHECK (discarded IN ('Y', 'N')),
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);

-- 11. AGENT_MESSAGES (append-only; seq assigned inside a tx after locking conversation)
CREATE TABLE agent_messages (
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

-- 12. REGISTRY_V2_AUDIT (append-only audit trail for v2 modules; actor comes from auth context)
CREATE TABLE registry_v2_audit (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    entity_type text NOT NULL,   -- brain, config, agent, draft, version, guardrail, testcase, scenario, mapping, conversation
    entity_id   uuid NOT NULL,
    agent_id    uuid,            -- nullable (NULL for brain/config)
    action      text NOT NULL,   -- create, put, patch, discard, publish
    actor       text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT clock_timestamp()
);

-- Partial unique indexes (allow reusing names / mappings after discarded = 'Y')
CREATE UNIQUE INDEX uq_brains_name_active
    ON brains(name) WHERE discarded = 'N';
CREATE UNIQUE INDEX uq_agents_name_active
    ON agents(name) WHERE discarded = 'N';
CREATE UNIQUE INDEX uq_scenarios_agent_name_active
    ON agent_scenarios(agent_id, name) WHERE discarded = 'N';
CREATE UNIQUE INDEX uq_tc_scen_pair_active
    ON agent_testcase_scenarios(testcase_id, scenario_id) WHERE discarded = 'N';

-- Active-row lookup & in-use check indexes (brains(id) and agent_configs(id) intentionally skipped)
CREATE INDEX idx_agents_brain_active
    ON agents(brain_id) WHERE discarded = 'N';
CREATE INDEX idx_agents_config_active
    ON agents(config_id) WHERE discarded = 'N';
CREATE INDEX idx_drafts_agent_active
    ON agent_drafts(agent_id, updated_at DESC) WHERE discarded = 'N';
CREATE INDEX idx_drafts_brain_active
    ON agent_drafts(brain_id) WHERE discarded = 'N';
CREATE INDEX idx_drafts_config_active
    ON agent_drafts(config_id) WHERE discarded = 'N';
CREATE INDEX idx_versions_agent_active
    ON agent_versions(agent_id, version_number DESC) WHERE discarded = 'N';
CREATE INDEX idx_guardrails_agent_active
    ON agent_guardrails(agent_id, priority) WHERE discarded = 'N' AND enabled = true;
CREATE INDEX idx_testcases_agent_active
    ON agent_testcases(agent_id) WHERE discarded = 'N';
CREATE INDEX idx_scenarios_agent_active
    ON agent_scenarios(agent_id) WHERE discarded = 'N';
CREATE INDEX idx_tc_scen_scenario_active
    ON agent_testcase_scenarios(scenario_id, sort_order) WHERE discarded = 'N';
CREATE INDEX idx_conversations_agent_active
    ON agent_conversations(agent_id, created_at DESC) WHERE discarded = 'N';
CREATE INDEX idx_brains_created_active
    ON brains(created_at DESC, id DESC) WHERE discarded = 'N';
CREATE INDEX idx_v2_audit_entity
    ON registry_v2_audit(entity_type, entity_id, id DESC);
