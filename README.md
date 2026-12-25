# agent-registry
Agent Registry by Shahid and Suresh

## Versioned agent configuration over gRPC

This repository owns the [agents.v1.AgentRegistry contract](registry_api/registry.proto) and SQLite revision store. The [agent service](https://github.com/Md-Shahid-27/agent-service) resolves a published configuration for each job. The [MCP service](https://github.com/Md-Shahid-27/mcp-service) independently controls which tools are currently available.

## Start locally

Use Python 3.12. Run from this checkout. Set the same absolute AGENT_REGISTRY_SOCKET on the agent service. The DB defaults to run/agents.db and can be moved with AGENT_REGISTRY_DB.

```sh
python3 -m venv .venv
.venv/bin/pip install -r requirements.lock
.venv/bin/python -m unittest -v
export AGENT_REGISTRY_SOCKET="$PWD/run/agent-registry.sock"
.venv/bin/python -m registry.server
```

The server binds a private Unix socket. All callers with socket access can manage configurations. Run under one trusted development identity and limit the directory to mode 0700. Before multi-user deployment, separate administration from resolution with authenticated identities and authorization. Do not store secrets in prompts. The registry contains no model credentials, server commands or endpoint URLs.

## API workflow

In a second terminal in this directory, use the JSON client below. It calls the same gRPC API as other clients. The default relative socket works when both shells start in this directory.

```sh
# Create version 1 in DRAFT status.
echo '{"agent_id":"ops","config":{"system_prompt":"Report checkout health.","max_steps":5,"timeout_seconds":60,"access":[{"server":"workspace","tools":["read_get_service_health"]}]}}' | .venv/bin/python -m registry.cli CreateAgent

# Review and publish exactly the version you checked.
echo '{"agent_id":"ops","version":1}' | .venv/bin/python -m registry.cli GetAgent
echo '{"agent_id":"ops","version":1}' | .venv/bin/python -m registry.cli PublishAgent

# Pin billing to published version 1.
echo '{"system":"billing","agent_id":"ops","version":1}' | .venv/bin/python -m registry.cli SelectConfig

# Save a complete replacement as draft version 2.
echo '{"agent_id":"ops","expected_version":1,"config":{"system_prompt":"Summarize supplied text only."}}' | .venv/bin/python -m registry.cli DraftAgent
echo '{"limit":20}' | .venv/bin/python -m registry.cli ListAgents
echo '{"system":"billing"}' | .venv/bin/python -m registry.cli ResolveAgent
```

| RPC | Behavior |
|---|---|
| CreateAgent | Creates a unique ID and first draft. A duplicate returns ALREADY_EXISTS. |
| DraftAgent | Appends a new draft. Stale expected_version returns ABORTED. |
| GetAgent | Returns a specific revision, or the latest including drafts if version is omitted. |
| ListAgents | Latest revision per ID, sorted by ID. Pass after_id to continue. Default 50, maximum 100. |
| PublishAgent | Publishes only the latest revision. A newer draft leaves the last published version active. |
| SelectConfig | Pins a system to an explicit published revision. Repeat with an earlier version to roll back. |
| ResolveAgent | Supply either agent_id for the latest published version or system for the pinned version. Missing published configurations return NOT_FOUND. |

Each configuration requires system_prompt. An omitted model selects the provider default. Zero max_steps or timeout_seconds inherits the worker limits. Tool names are the raw MCP names before client prefixes. The access list is restrictive. Empty access grants no tools and wildcard grants are rejected. The agent checks deployment policy separately.

## Contract maintenance

The generated bindings are included. After changing the contract, install grpcio-tools==1.86.1 in a development environment and run the following. Update the agent-service copy of registry_api in the same release. Neither repository imports from a sibling checkout.

```sh
python -m grpc_tools.protoc -I. --python_out=. --grpc_python_out=. registry_api/registry.proto
```
