# Agent Registry Architecture Overview

The Agent Registry is a versioned configuration control plane built with **Go** and the **Kratos v2** microservice framework.

## Architectural Layers

```
┌──────────────────────────────────────────────────────────────────────┐
│  cmd/registry  (Kratos App composition root)                         │
│  cmd/server    (Backward-compatible wrapper -> bin/server)           │
│  cmd/registryctl (CLI invoking agents.v1.AgentRegistry over Unix)    │
└──────────────────────────────┬───────────────────────────────────────┘
                               │
┌──────────────────────────────▼───────────────────────────────────────┐
│  internal/bootstrap (DI, structured slog/Kratos logger, lifecycle)   │
└───────────────┬──────────────────────────────────┬───────────────────┘
                │                                  │
┌───────────────▼────────────────┐   ┌─────────────▼───────────────────┐
│  internal/server (Kratos)      │   │  internal/config (YAML + env)   │
│   ├─ gRPC (Unix + opt TCP)     │   └─────────────────────────────────┘
│   └─ HTTP (opt loopback + /healthz, /readyz)
│  internal/middleware           │
│   └─ Recovery, Timeout, Logging│
│  internal/transport            │
│   ├─ socket (0700/0600 Unix)   │
│   ├─ compat (agents.v1 gRPC)   │
│   └─ v1 (agents.registry.v1)   │
└───────────────┬────────────────┘
                │
┌───────────────▼──────────────────────────────────────────────────────┐
│  internal/service/registry  (Application service & use cases)        │
│   └─ Transport-independent, stdlib + internal/domain/* only          │
└───────────────┬──────────────────────────────────────────────────────┘
                │
┌───────────────▼──────────────────────────────────────────────────────┐
│  internal/domain  (Framework-independent, Go stdlib ONLY)            │
│   ├─ errors   (Code enum, Reason constants, typed Error)             │
│   ├─ agent    (Entities, limits, Normalize, Validate, ApplyPatch)    │
│   └─ registry (Repository, Tx, ModelCatalog interfaces)              │
└───────────────▲──────────────────────────────────────────────────────┘
                │ implements
┌───────────────┴──────────────────────────────────────────────────────┐
│  internal/data                                                       │
│   ├─ cache      (Lock-free atomic ModelCatalog snapshot)             │
│   ├─ persistence (pgxpool lifecycle + split SQL queries)             │
│   └─ repository (Postgres + binary protobuf codec, Memory fake)      │
└──────────────────────────────────────────────────────────────────────┘
```

## Dual-API Strategy

| Surface | Contract | Transport | Consumers |
|---|---|---|---|
| Backward-compatible gRPC | `agents.v1.AgentRegistry` (`registry_api/registry.proto`) | Private Unix socket (`AGENT_REGISTRY_SOCKET`, `0700` dir / `0600` socket) | `agent-service`, `registryctl`, existing scripts |
| Kratos v1 gRPC & HTTP | `agents.registry.v1.AgentRegistry` (`api/registry/v1/registry.proto`) | Unix socket gRPC, optional TCP gRPC (`REGISTRY_GRPC_ADDR`), optional loopback HTTP (`REGISTRY_HTTP_ADDR`) | New Go/HTTP/REST clients |

## Request & Concurrency Guarantees

- **Per-agent serialization**: PostgreSQL `SELECT ... FROM agent_heads WHERE agent_id=$1 FOR UPDATE` inside a transaction (`WithinTx`). `MemoryRepository` mirrors this atomically with a staged write overlay under a mutex.
- **Optimistic concurrency**: `DraftAgent`, `UpdateAgent`, `RestoreVersion`, and `PublishAgent` require matching `expected_version` / latest `version`; stale writes fail with `ABORTED` (`409`).
- **Validate-before-publish**: `Publish` validates the revision configuration against current policy and model catalog before marking `published = true`.
- **Immutable revisions & explicit pins**: Drafts never overwrite published revisions. System bindings (`SelectConfig`) always point to explicit published versions and never auto-advance.
- **Safe logging & recovery**: Custom recovery and logging middleware never log request payloads, prompts, or DSNs.

## Cross-Repository Boundaries

- `agent-service` resolves published agent revisions over `AGENT_REGISTRY_SOCKET` via `agents.v1.AgentRegistry/ResolveAgent`.
- `mcp-service/tests/test_integration.py` invokes the legacy Python `registry.server` and `registry.cli`, which remain intact under `registry/`.
