# Module Dependency Map

## Strict Dependency Rule (Acyclic DAG)

Dependencies MUST only flow downward:

```mermaid
flowchart TD
    CMD["cmd/registry, cmd/server, cmd/registryctl"] --> SERVER["internal/server"]
    CMD --> CONFIG["internal/config"]
    CMD --> DATA["internal/data/*"]
    CMD --> SVC["internal/service/registry"]
    CMD --> SOCKET["internal/transport/socket"]

    SERVER --> TV1["internal/transport/v1"]
    SERVER --> TCOMPAT["internal/transport/compat"]
    SERVER --> MW["internal/middleware"]

    TV1 --> SVC
    TV1 --> APIV1["api/registry/v1"]
    TCOMPAT --> SVC
    TCOMPAT --> REGAPI["registry_api"]

    DATA --> DOMREG["internal/domain/registry"]
    DATA --> DOMAGENT["internal/domain/agent"]
    DATA --> DOMERR["internal/domain/errors"]
    DATA --> REGAPI

    SVC --> DOMREG
    SVC --> DOMAGENT
    SVC --> DOMERR

    DOMREG --> DOMAGENT
    DOMREG --> DOMERR
    DOMAGENT --> DOMERR
```

## Layer Import Restrictions

| Layer / Package | Allowed Internal Imports | Allowed External Imports | Forbidden Imports |
|---|---|---|---|
| `internal/domain/errors` | None | Go stdlib only | Kratos, gRPC, protobuf, pgx |
| `internal/domain/agent` | `internal/domain/errors` | Go stdlib only | Kratos, gRPC, protobuf, pgx |
| `internal/domain/registry` | `internal/domain/agent`, `internal/domain/errors` | Go stdlib only | Kratos, gRPC, protobuf, pgx |
| `internal/service/registry` | `internal/domain/*` | Go stdlib only (optional minimal `log/slog`) | Kratos, gRPC, protobuf, pgx, `internal/data`, `internal/server`, `internal/transport` |
| `internal/config` | None | Go stdlib, `gopkg.in/yaml.v3` (or Kratos config) | `internal/data`, `internal/server`, `internal/transport` |
| `internal/data/cache` | `internal/domain/registry` | Go stdlib only | Kratos, gRPC, pgx |
| `internal/data/persistence` | None | Go stdlib, `github.com/jackc/pgx/v5` | Kratos, gRPC, `internal/domain` |
| `internal/data/repository` | `internal/domain/*`, `internal/data/persistence`, `registry_api` | Go stdlib, `pgx/v5`, `protobuf` | Kratos, gRPC servers |
| `internal/middleware` | `internal/domain/errors` | Go stdlib, Kratos `middleware`, `log`, `errors` | `internal/data`, `internal/domain/agent` |
| `internal/transport/socket` | None | Go stdlib only | Kratos, pgx, protobuf |
| `internal/transport/compat` | `internal/domain/*`, `internal/service/registry`, `registry_api` | Go stdlib, `grpc/codes`, `grpc/status` | `internal/data`, `pgx`, Kratos HTTP |
| `internal/transport/v1` | `internal/domain/*`, `internal/service/registry`, `api/registry/v1` | Go stdlib, Kratos `errors` | `internal/data`, `pgx` |
| `internal/server` | `internal/config`, `internal/middleware`, `internal/transport/*`, `api/registry/v1`, `registry_api` | Kratos `transport/grpc`, `transport/http`, `log`, `google.golang.org/grpc` | `internal/data` |
| `cmd/registry`, `cmd/server` | All `internal/*` (composition root) | Kratos `kratos/v2`, `log` | — |
| `cmd/registryctl` | `internal/transport/socket`, `registry_api` | Go stdlib, `grpc`, `protobuf` | `internal/data`, `pgx`, Kratos server |

## Ownership Matrix (Conflict-Free Parallelism)

| Owner | Exclusive Writable Paths |
|---|---|
| Agent 0 (Architect) | `docs/refactor/MASTER_TRACKER.md`, `docs/refactor/architecture-decisions.md`, `docs/refactor/dependency-map.md`, `docs/refactor/checkpoint-log.md`, `docs/architecture/`, `cmd/registry/`, `cmd/server/`, `cmd/registryctl/`, `Makefile`, `README.md`, `go.mod`, `go.sum` |
| Agent 1 (Auditor) | `docs/refactor/repository-audit.md` |
| Agent 2 (Domain) | `internal/domain/` |
| Agent 3 (Registry) | `internal/service/registry/` |
| Agent 4 (API) | `api/`, `internal/server/`, `internal/transport/`, `internal/middleware/` |
| Agent 5 (Infrastructure) | `internal/data/`, `internal/config/`, `configs/`, `migrations/002_registry_hardening.sql`, `sql/registry.sql` |
| Agent 6 (QA) | `tests/`, `docs/refactor/test-report.md` |
| Agent 7 (Performance & Security) | `docs/refactor/performance-security-review.md` |

## Cross-Repository Consumers (Read-Only)

| Consumer Repo | File | Contract Used |
|---|---|---|
| `agent-service` | `runtime/agent/registry.py`, `registry_api/registry.proto` | `agents.v1.AgentRegistry/ResolveAgent` over Unix socket `AGENT_REGISTRY_SOCKET` |
| `mcp-service` | `tests/test_integration.py` | Spawns `python -m registry.server` + `python -m registry.cli` (`CreateAgent`, `PublishAgent`, `SelectConfig`, `DraftAgent`) |
