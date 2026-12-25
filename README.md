# agent-registry
Agent Registry by Shahid and Suresh

## Versioned agent configuration over gRPC

This repository owns the [agents.v1.AgentRegistry contract](registry_api/registry.proto) and SQLite revision store. The [agent service](https://github.com/Md-Shahid-27/agent-service) resolves a published configuration for each job. The [MCP service](https://github.com/Md-Shahid-27/mcp-service) independently controls which tools are currently available.

## Start locally

Use Python 3.12. Run from this checkout. Set the same absolute AGENT_REGISTRY_SOCKET on both the agent and model processes. The DB defaults to run/agents.db and can be moved with AGENT_REGISTRY_DB.

```sh
python3 -m venv .venv
.venv/bin/pip install -r requirements.lock
.venv/bin/python -m unittest -v
# Replace these placeholders with model IDs available to the configured provider.
export AGENT_MODELS=example-model,second-model
export AGENT_REGISTRY_SOCKET="$PWD/run/agent-registry.sock"
.venv/bin/python -m registry.server
```

The server binds a private Unix socket. All callers with socket access can manage configurations. Run under one trusted development identity and limit the directory to mode 0700. Before multi-user deployment, separate administration from resolution with authenticated identities and authorization. Do not store secrets in prompts. The registry contains no model credentials, server commands or endpoint URLs.

## Create, review and publish

Use the registry CLI in a second terminal in this directory. It reads protobuf JSON on stdin and calls the gRPC API. Replace example-model in [create.json](examples/create.json) with the exact provider ID you want. ListModels returns the operator catalog from AGENT_MODELS. When unset, the list is empty and syntactically valid model IDs are accepted. The registry does not contact the provider to verify availability.

```sh
echo '{}' | .venv/bin/python -m registry.cli ListModels
.venv/bin/python -m registry.cli CreateAgent < examples/create.json
echo '{"agent_id":"ops","version":1}' | .venv/bin/python -m registry.cli GetAgent
echo '{"agent_id":"ops","version":1}' | .venv/bin/python -m registry.cli PublishAgent
echo '{"system":"billing","agent_id":"ops","version":1}' | .venv/bin/python -m registry.cli SelectConfig
```

## Edit without changing live behavior

```sh
# Update two fields, retaining the prompt, model and access grants.
.venv/bin/python -m registry.cli UpdateAgent < examples/update.json
echo '{"agent_id":"ops"}' | .venv/bin/python -m registry.cli ListVersions
echo '{"agent_id":"ops","version":2}' | .venv/bin/python -m registry.cli PublishAgent

# The agent ID now selects v2. Billing remains pinned to v1 until explicitly changed.
echo '{"agent_id":"ops"}' | .venv/bin/python -m registry.cli ResolveAgent
echo '{"system":"billing"}' | .venv/bin/python -m registry.cli ResolveAgent

# DraftAgent replaces the entire configuration. Omitting access grants no tools.
echo '{"agent_id":"ops","expected_version":2,"config":{"model":"example-model","system_prompt":"Summarize supplied text."}}' | .venv/bin/python -m registry.cli DraftAgent
echo '{"agent_id":"ops","expected_version":3,"source_version":1}' | .venv/bin/python -m registry.cli RestoreVersion
```

| RPC | Behavior |
|---|---|
| CreateAgent | Create a unique agent with version 1 in draft. |
| DraftAgent | Append a full replacement draft. |
| UpdateAgent | Append a draft with changed fields only. Supply fields such as ["seed","access"] with an empty config to clear those settings. Repeated fields replace the entire list. |
| ListModels | List configured provider model IDs. |
| PublishAgent | Publish the exact latest revision. |
| GetAgent | Read a specific revision or the latest including drafts. |
| ListAgents | Latest revisions by ID, paginated with after_id and limit. |
| ListVersions | Newest first. Use before_version and limit to page. |
| RestoreVersion | Copy an older revision to a new draft. |
| SelectConfig | Pin a system to an explicit published revision, including rollback. |
| ResolveAgent | Resolve a system binding or published agent ID. An explicit version with agent_id pins provider calls. |

Draft, update and restore require expected_version matching the latest revision. A stale edit returns ABORTED. Publish the reviewed draft before running it. System bindings never advance automatically.

## Configuration

- model and system_prompt are mandatory. Include trusted operating instructions in the prompt. No local prompt is appended.
- Optional sampling fields are temperature (0–2), top_p (0–1), seed (signed 32-bit), frequency_penalty and presence_penalty (−2 to 2). Omitted fields are omitted on the provider call. Explicit zero is preserved. Only set parameters supported by the selected provider and model. A seed and low temperature cannot guarantee identical replies.
- Registry defaults for omitted or zero budgets are 10 steps, 110 seconds, 2048 completion tokens, 8000 task characters and 12000 tool-output characters. Values are saved with each version. Worker safety ceilings can further restrict them.
- access contains trusted server aliases and exact raw MCP tool names. Empty access disables all tools. Deployment credentials and endpoint URLs stay outside agent records.

**Migration:** Existing incomplete versions are retained for inspection. Use UpdateAgent with the latest expected_version, a model ID and any desired changes to materialize new limits. Publish the resulting revision and reselect it for each pinned system. Old incomplete profiles cannot execute.

## Contract maintenance

The generated bindings are included. After changing the contract, install grpcio-tools==1.86.1 in a development environment and run the following. Update the agent-service copy of registry_api in the same release. Neither repository imports from a sibling checkout.

```sh
python -m grpc_tools.protoc -I. --python_out=. --grpc_python_out=. registry_api/registry.proto
```
