# Refactor Decisions — `agent-registry`

## ADR-R01: Share Single `pgxpool.Pool` with GORM
- **Context:** `bootstrap.Build` opened two independent PostgreSQL pools (`pgxpool.Pool` + GORM `database/sql`), doubling `max_conns` (up to 32 connections when configured for 16).
- **Decision:** Keep both v1 (`pgx`/`sqlc`) and v2 (`GORM`) working, and attach GORM to the existing `pgxpool.Pool` using `github.com/jackc/pgx/v5/stdlib.OpenDBFromPool(pool)` (`postgres.New(postgres.Config{Conn: sqlDB})`).
- **Why:** Zero schema/API changes, halves connection count, unifies `/readyz` pool health, and keeps GORM for v2 modules without a rewrite.
- **Alternative rejected:** Rewriting v2 back to `sqlc` (violates user's ORM requirement) or rewriting v1 to GORM (unnecessary high-risk rewrite).

## ADR-R02: Keep Dual Package Layout Intact for Now (Targeted Fixes Over Churn)
- **Context:** v1 uses `domain` → `service/registry` → `transport/{v1,compat}` → `data/{cache,persistence,repository}`, while v2 uses `biz` → `service` → `data`.
- **Decision:** Do **not** rename/move `internal/biz/brain.go`, `internal/service/brain.go`, or `internal/data/brain.go` in this pass. Instead fix all real bugs, security bypasses, concurrency issues, and double queries inside them.
- **Why:** Preserves the clean Kratos v2 layout the user explicitly requested for new modules while avoiding massive import churn across working v1 code and tests.

## ADR-R03: Add In-Memory `BrainRepo` for `storage.driver=memory`
- **Context:** `BrainService` was skipped in `memory` mode, causing `404`/`Unimplemented` on `/v1/brains` for local dev and tests.
- **Decision:** Add `internal/data/brain_memory.go` implementing `biz.BrainRepo` with mutex synchronization and in-memory audit recording, wired into `bootstrap.Build` when `storage.driver == "memory"`.
- **Why:** Gives all 3 public API contracts consistent behavior across both `postgres` and `memory` drivers.

## ADR-R04: Add `migrations/005_brain_indexes.sql` Instead of Editing `004`
- **Context:** `004_agent_registry_v2.sql` has already been applied to `agent-studio`; editing it would fail SHA-256 checksum verification in `registry_migrations`.
- **Decision:** Add `migrations/005_brain_indexes.sql` with `CREATE INDEX IF NOT EXISTS idx_brains_created_active ON brains(created_at DESC, id DESC) WHERE discarded = 'N';`.
- **Why:** Strictly preserves migration checksum integrity and existing data.

## ADR-R05: Respect Existing Test-File Constraint
- **Context:** Earlier instructions specified "no new test files" during the v2 refactor; existing test suites must stay intact and green.
- **Decision:** Fix bugs/flakiness in existing tests (`auth_test.go`, `server_test.go`, `socket_test.go`, `compat_contract_test.go`) and run live end-to-end verification of `BrainService` against `agent-studio` Postgres (`127.0.0.1:5433`), without adding new `*_test.go` files. Document remaining unit-test coverage gap for v2 in `TECHNICAL_DEBT.md`.

## ADR-R06: Keep `cmd/server` and `registry/` Intact (Hardened)
- **Context:** `agent-service` and `mcp-service` depend on `bin/server` and legacy `registry/` Python files.
- **Decision:** Keep both, hardening `registry/server.py`, `registry/store.py`, and `scripts/import_sqlite.py` without changing public RPC contracts.
