# Agent lifecycle and execution policy

## Rolling out a revision

Run `make migrate` before starting the new registry. Migration 003 adds the archive flag and audit table. Update all workers before publishing policies. Older workers can ignore new protobuf fields. Stop older registry instances before using archive because their queries do not check the archive flag.

The registry controls each revision's model, provider profile, prompt, generation parameters, budgets and MCP tool grants. The deployment owns credentials, endpoint addresses, sandbox images and hard resource limits. Agent requests choose a system or agent ID. They cannot supply provider credentials or change a published revision.

A create or full draft request can use this configuration.

```json
{
  "agent_id": "reports",
  "config": {
    "system_prompt": "Summarize read-only health reports.",
    "provider": "private",
    "model": "example-model",
    "max_steps": 5,
    "max_tool_calls": 2,
    "disable_sandbox": true,
    "access": [{"server": "reports", "tools": ["health"]}]
  }
}
```

- The registry validates provider names and model IDs. The model worker resolves the named profile locally. An empty provider selects the default if enabled. An unavailable profile fails the request.
- `access` selects trusted server names and original tool names before prefixing. A grant cannot expand a worker allowlist. Empty access permits no tools.
- `disable_sandbox` excludes entire sandbox-capable servers, including unclassified servers. Only mark a server `sandbox_capable: false` if it exclusively exposes non-sandbox capabilities. The workspace server supports code execution.
- `max_tool_calls` accepts 0 through 100. Zero avoids MCP connections. Omission uses the existing step and time ceilings. Leave room for a final model turn in `max_steps`.
- Use an explicit update mask to clear a field or set a non-optional boolean to false. For example, `{"expected_version":2,"fields":["disable_sandbox","max_tool_calls"]}` clears both restrictions on a new draft. Review tool grants before publishing.

## Archive and restore access

These operations use `agents.registry.v1.AgentRegistry` on gRPC and the following HTTP routes. The legacy runtime can continue using `agents.v1.ResolveAgent`.

| RPC | HTTP | Request |
|---|---|---|
| ArchiveAgent | POST /v1/agents/reports:archive | `{"expected_version": 3}` |
| UnarchiveAgent | POST /v1/agents/reports:unarchive | `{"expected_version": 3}` |
| GetLifecycle | GET /v1/agents/reports/lifecycle | No body |
| ListAudit | GET /v1/agents/reports/audit?limit=20 | Optional exclusive before_id cursor |

Archive checks the latest revision including drafts, then changes the agent's availability without changing its version. Archived agents disappear from active listings. Drafting, publishing, selecting and resolving them are blocked, even through existing pins. History remains readable. Unarchiving reactivates existing selections unless they were reassigned. Archive does not cancel an in-flight provider or guest request. Subsequent model turns must resolve the pinned revision again.

Audit records start at deployment. Entries include an ID, UTC timestamp, actor role, agent, revision, action and applicable system. A clone records create, and updates and restored revisions record draft. Roles identify the local socket or network admin, not individual people. Events are committed with their changes. The development memory backend loses events at restart. Read newest first and pass the last ID as `before_id` for the next page.

## Observability

Authenticated readers can scrape `GET /metrics` on the optional HTTP listener. Counters cover completed RPCs, errors and total elapsed seconds with a gauge for in-flight handlers. They aggregate the private socket and both optional listeners. Authentication failures rejected before dispatch are excluded. No caller-supplied labels are used.

The agent generates a 32-character hexadecimal job ID and passes it to the model and registry over internal gRPC. Match structured logs using `job_id`. The sandbox worker uses separate per-VM session IDs. These identifiers do not confer access.
