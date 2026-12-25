# Architecture Decision Records (ADRs)

## ADR-001: Dual-API Compatibility Strategy (Kratos `v1` + Legacy `agents.v1`)
- **Status**: ACCEPTED
- **Context**: `agent-service` (sibling repo) calls `agents.v1.AgentRegistry/ResolveAgent` over Unix socket `AGENT_REGISTRY_SOCKET` using vendored `registry_api/registry.proto` (no `go_package`, package `agents.v1`). `mcp-service/tests/test_integration.py` invokes `python -m registry.server` and `python -m registry.cli`.
- **Decision**:
  1. Keep `registry_api/` and `registry/` (Python) untouched for cross-repo compatibility.
  2. Define the new Kratos API contract under `api/registry/v1/` (`agents.registry.v1.AgentRegistry` + `error_reason.proto` with HTTP transcoding annotations).
  3. Register **both** `agents.v1.AgentRegistry` (via `internal/transport/compat`) and `agents.registry.v1.AgentRegistry` (via `internal/transport/v1`) on the Kratos gRPC server over the private Unix socket (`AGENT_REGISTRY_SOCKET`).
  4. Provide an optional Kratos HTTP server (`REGISTRY_HTTP_ADDR`, disabled by default or loopback-only when enabled) with REST endpoints and `/healthz` + `/readyz` probes.
  5. Maintain `cmd/server` as a thin alias calling the same composition root as `cmd/registry` so existing scripts invoking `bin/server` continue to work.
- **Consequences**: Zero breaking changes to sibling repos while unlocking full Kratos HTTP/gRPC transports, structured errors, and middleware.

## ADR-002: Pure, Framework-Independent Domain Layer
- **Status**: ACCEPTED
- **Context**: The uncommitted Go port coupled protobuf types, gRPC status codes, pgx errors, and business rules in `internal/registry/`.
- **Decision**: `internal/domain/` (`errors`, `agent`, `registry`) imports **only the Go standard library**. No Kratos, gRPC, protobuf, or pgx imports are permitted.
  - Field-mask patching uses explicit `Patch` struct / field-name set with pointer optional fields (`*float64`, `*int32`) and `AccessSet bool` so explicit zeros (`0`, `0.0`) and clearing repeated `access` grants preserve exact proto3 presence semantics without copying unknown protobuf fields.
  - Domain errors use typed `*errors.Error` with canonical `Code` values (`InvalidArgument`, `NotFound`, `AlreadyExists`, `Aborted`, `FailedPrecondition`, `ResourceExhausted`, `DataLoss`, `Unavailable`, `Internal`).
- **Consequences**: Domain rules are fast, deterministic, easy to fuzz/test, and immune to transport or storage churn.

## ADR-003: Repository Interface Ownership & Transaction Abstraction
- **Status**: ACCEPTED
- **Context**: Mutating operations (`CreateAgent`, `DraftAgent`, `UpdateAgent`, `RestoreVersion`, `PublishAgent`, `SelectConfig`) require atomic per-agent version serialization (`SELECT ... FOR UPDATE` on `agent_heads` in PostgreSQL).
- **Decision**: Place `Repository` and `Tx` interfaces in `internal/domain/registry/repository.go`:
  - `Repository.Read(ctx) Reader` (non-transactional reads; or direct read methods on `Repository`)
  - `Repository.WithinTx(ctx, fn func(ctx context.Context, tx Tx) error) error`
  - `Tx` exposes `CreateHead`, `LockHead`, `AdvanceHead`, `InsertDraft`, `Publish`, `FindRevision`, `FindLatestRevision`, `FindLatestPublished`, `Pin`, `ResolveSystem` so all validation and optimistic-concurrency checks stay in `internal/service/registry/` while storage owns row locking and rollback.
  - Explicitly clear returned result pointers on transaction error (fixing the pre-existing `PublishAgent` rollback return bug).
  - Return distinct typed domain errors for unique constraint violations (`agent_heads_pkey` → `AlreadyExists`, others → `Aborted` or `Unavailable`).
- **Consequences**: Both PostgreSQL (`internal/data/repository/postgres.go`) and the thread-safe in-memory adapter (`internal/data/repository/memory.go`) obey the exact same transactional semantics.

## ADR-004: Binary Protobuf Compatibility for Stored Configurations
- **Status**: ACCEPTED
- **Context**: Existing PostgreSQL rows (and `scripts/import_sqlite.py`) store serialized `agents.v1.Configuration` protobuf bytes in `revisions.config`.
- **Decision**: Isolate protobuf serialization in `internal/data/repository/codec.go`. Domain stays protobuf-free while PostgreSQL reads/writes the exact wire format of `agents.v1.Configuration`.
- **Consequences**: Zero data migration required for existing databases.

## ADR-005: Fix `FindRevision` Query Plan & Collation Alignment
- **Status**: ACCEPTED
- **Context**: Audit found `sql/registry.sql`'s dynamic `OR` predicates in `FindRevision` can defeat the `published_versions` partial index under generic plans, and `selections` columns omitted `COLLATE "C"`.
- **Decision**:
  - Split `FindRevision` into focused SQL queries: `GetRevisionByVersion`, `GetLatestRevision`, `GetLatestPublishedRevision`.
  - Keep `migrations/001_registry.sql` unchanged for existing environments and add `migrations/002_registry_hardening.sql` (non-destructive documentation/constraints alignment using `COLLATE "C"` only where safe).
  - Tune `pgxpool.Config` explicitly (MaxConns, MinConns, MaxConnLifetime, MaxConnIdleTime, HealthCheckPeriod).

## ADR-006: Hardened Private Unix Socket & Graceful Lifecycle
- **Status**: ACCEPTED
- **Context**: Audit flagged missing stale-socket cleanup, `net.Listen` → `os.Chmod(0600)` race window, lack of `Lstat`/UID verification on the socket directory, and unbounded `GracefulStop()`.
- **Decision**:
  - `internal/transport/socket/socket.go` verifies the parent directory with `os.Lstat` (must be a directory, not a symlink, owned by current UID on Unix, mode `0700` — zero group/other bits).
  - Checks any pre-existing socket path: fails if another live process is listening; removes only stale Unix socket files (`os.ModeSocket`).
  - Sets `chmod 0600` immediately inside the `0700` directory before accepting RPCs (note: directory `0700` already prevents unauthorized access during creation).
  - Kratos `app.New(...)` handles `SIGINT`/`SIGTERM` with a bounded stop timeout (`stop_timeout`, default 5s) and closes the `pgxpool` cleanly after servers drain.

## ADR-007: Dynamic-Compatible Model Catalog & Read Safety
- **Status**: ACCEPTED
- **Context**: Python reads `AGENT_MODELS` per call; the Go port parsed it once at startup. Also, unbounded config/env reloading could add risk.
- **Decision**: Inject a `domain/registry.ModelCatalog` interface (backed by `internal/data/cache/model_catalog.go`). It stores a sorted, deduplicated immutable snapshot slice (`atomic.Pointer[[]string]`) initialized from config/env and supports explicit `Reload(raw)` without locks or allocations on `ListModels()`/`Contains()`.

## ADR-008: Structured Logging, Kratos Error Mapping, & Security Defaults
- **Status**: ACCEPTED
- **Context**: The Go port swallowed unexpected DB errors silently without logging and had no HTTP/gRPC middleware.
- **Decision**:
  - Use Kratos `log` (wrapping stdlib `log/slog` JSON/text handler) injected explicitly — no package-global logger mutation.
  - Middleware stack: `recovery`, `logging` (without logging prompt text or secrets!), `timeout` (5s default).
  - Unexpected storage errors are logged server-side with structured error class and sanitized client message (`Registry storage unavailable`).
  - HTTP server binds loopback (`127.0.0.1`) by default and is opt-in via config (`http.enabled: false` default unless `REGISTRY_HTTP_ADDR` is explicitly set) to avoid widening the unauthenticated attack surface.
  - `internal/domain/agent` preserves exact parity for: regex anchoring, rune-based prompt length (`<= 16000`), `NaN`/`±Inf` rejection, `max_steps` (1..100, default 10), `timeout_seconds` (1..3600, default 110), `max_completion_tokens` (1..1000000, default 2048), `max_task_chars` (1..1000000, default 8000), `tool_output_chars` (1..65536, default 12000), max 16 servers, max 128 tools, no duplicate servers/tools, no empty grants.

## ADR-009: Obsolete Package Cleanup
- **Status**: ACCEPTED
- **Context**: After CP-06 integration completes, `internal/registry/`, `internal/local/`, and `internal/db/` would duplicate the refactored packages.
- **Decision**: Remove `internal/registry/`, `internal/local/`, and `internal/db/` in CP-06 once all callers and tests have migrated to the new package tree. Keep `registry/` (Python), `registry_api/` (shared proto + bindings), `migrations/`, `scripts/import_sqlite.py`, and `examples/`.

## ADR-010: Toolchain & Verification Strategy
- **Status**: ACCEPTED
- **Context**: Host `/usr/bin/go` is `1.22.2` while `go.mod` specifies `go 1.23.0` (cached toolchain `go1.23.0` auto-invoked by Go). `github.com/go-kratos/kratos/v2 v2.9.2` requires Go 1.22. No local PostgreSQL daemon is currently installed on this host.
- **Decision**:
  - Pin `github.com/go-kratos/kratos/v2 v2.9.2` and `google.golang.org/genproto/googleapis/api` (for `google.api.http` annotations).
  - Run full unit, service, contract, HTTP/gRPC Kratos integration, race, and benchmark tests against the thread-safe in-memory repository AND compile-verify the PostgreSQL repository adapter cleanly.
  - Keep `TEST_DATABASE_URL`-gated PostgreSQL integration tests in `tests/integration/` and `tests/test_registry.py` so CI/operators with PostgreSQL execute full DB verification without false passes.
