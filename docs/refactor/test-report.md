# Agent Registry Refactoring — Test & Quality Report

## Summary

- **Status**: PASS (1 live-PostgreSQL test explicitly skipped; 0 failures; 0 data races)
- **Top-Level Tests**: `71 passed / 0 failed / 1 skipped` (`192 passed / 0 failed / 1 skipped` including subtests)
- **Combined Statement Coverage** (`./internal/...` + `./tests/...`): **`76.2%`**
- **Race Detector** (`go test -race ./...`): **PASS** (exit code `0`)
- **Static Checks** (`gofmt -l`, `go vet ./tests/...`): **PASS** (exit code `0`)
- **Target Scope Added**:
  - [compat_contract_test.go](file:///home/affu/Affu%20Space/agent-registry/tests/contract/compat_contract_test.go)
  - [lifecycle_test.go](file:///home/affu/Affu%20Space/agent-registry/tests/integration/lifecycle_test.go)
  - [postgres_test.go](file:///home/affu/Affu%20Space/agent-registry/tests/integration/postgres_test.go)

---

## Test Execution Matrix

| Package | Top-Level (Pass/Skip/Fail) | Incl. Subtests (Pass/Skip/Fail) | Per-Package Coverage | Race |
|---|---:|---:|---:|---|
| `internal/config` | 8 / 0 / 0 | 30 / 0 / 0 | 98.0% | PASS |
| `internal/data/cache` | 4 / 0 / 0 | 4 / 0 / 0 | 94.3% | PASS |
| `internal/data/persistence` | 4 / 0 / 0 | 11 / 0 / 0 | 38.6% | PASS |
| `internal/data/repository` | 7 / 0 / 0 | 7 / 0 / 0 | 65.9% | PASS |
| `internal/domain/agent` | 6 / 0 / 0 | 48 / 0 / 0 | 85.3% | PASS |
| `internal/domain/errors` | 3 / 0 / 0 | 12 / 0 / 0 | 90.5% | PASS |
| `internal/domain/registry` | — | — | `[no test files]` | — |
| `internal/middleware` | 4 / 0 / 0 | 8 / 0 / 0 | 92.2% | PASS |
| `internal/server` | 1 / 0 / 0 | 1 / 0 / 0 | 82.4% | PASS |
| `internal/service/registry` | 9 / 0 / 0 | 13 / 0 / 0 | 79.0% | PASS |
| `internal/transport/compat` | 4 / 0 / 0 | 17 / 0 / 0 | 56.6% | PASS |
| `internal/transport/socket` | 7 / 0 / 0 | 7 / 0 / 0 | 78.9% | PASS |
| `internal/transport/v1` | 4 / 0 / 0 | 18 / 0 / 0 | 54.1% | PASS |
| `tests/contract` | 8 / 0 / 0 | 14 / 0 / 0 | `[no statements]` (43.9% of `./internal/...`) | PASS |
| `tests/integration` | 2 / 1 / 0 | 2 / 1 / 0 | `[no statements]` (subprocess/gated) | PASS |
| **Total** | **71 / 1 / 0** | **192 / 1 / 0** | **76.2% combined** | **PASS** |

Packages with no `_test.go` files: `api/registry/v1`, `cmd/registry`, `cmd/registryctl`, `cmd/server`, `internal/bootstrap`, `internal/domain/registry`, `registry_api`. Note that `internal/bootstrap`, `cmd/registry`, `cmd/registryctl`, `cmd/server`, `api/registry/v1`, and `registry_api` are exercised end-to-end by `tests/contract` and `tests/integration`.

---

## Wire & Behavioral Contract Parity (`agents.v1.AgentRegistry`)

Verified in `tests/contract/compat_contract_test.go` against the real Kratos application built via `bootstrap.Build` with `storage.driver: "memory"` over a hardened private Unix socket:

| `tests/test_registry.py` / Consumer Scenario | Go Contract Test | Result |
|---|---|---|
| `test_drafts_do_not_replace_selected_revision` | `TestDraftsDoNotReplaceSelectedRevision` | PASS (restart persistence covered in `TestPostgresEndToEnd`) |
| `test_duplicate_and_invalid` (`ALREADY_EXISTS`, wildcard `*` tool `INVALID_ARGUMENT`, stale publish `ABORTED`) | `TestDuplicateAndInvalid` | PASS |
| `test_concurrent_edits` (upgraded to 16 racing goroutines: 1 `OK`, 15 `ABORTED`) | `TestConcurrentEdits` | PASS |
| `test_partial_update_history_and_restore` (default `max_completion_tokens=2048`, explicit `0`/`0.0`, clear `access`, stale update `ABORTED`, `RestoreVersion` draft, `ListVersions` `[3,2,1]`) | `TestPartialUpdateHistoryAndRestore` | PASS |
| `test_catalog_and_invalid_settings` (sorted deduplicated catalog, empty/unavailable model, `top_p > 1`, negative `temperature`, `NaN`/`Inf` penalties) | `TestCatalogAndInvalidSettings` | PASS (6 subtests) |
| `test_implicit_update_and_explicit_clear` (`fields: ["seed", "access"]`, unpublished `ResolveAgent` → `NOT_FOUND`) | `TestImplicitUpdateAndExplicitClear` | PASS |
| `agent-service/runtime/model/service.py`: `ResolveAgent` with `agent_id` + explicit `version`; `system` + explicit `version` → `INVALID_ARGUMENT`; empty selector → `INVALID_ARGUMENT` | `TestResolveExplicitVersionAndSystemRejection` | PASS |
| `examples/create.json` + `examples/update.json` decode & apply cleanly with `example-model` | `TestExamplesCreateAndUpdateJSON` | PASS |

---

## Binary Lifecycle & HTTP/CLI Integration (`tests/integration/lifecycle_test.go`)

Verified against compiled binaries `bin/registry`, `bin/server`, and `bin/registryctl`:

- **`TestRegistryLifecycleAndCLI`** — **PASS**
  - Starts `bin/registry` with `REGISTRY_STORAGE_DRIVER=memory`, private temp Unix socket, `REGISTRY_HTTP_ADDR=127.0.0.1:<free>`, `AGENT_MODELS=other,example,example`.
  - Polls Unix socket and HTTP `/healthz` readiness.
  - Executes `bin/registryctl` for `ListModels` (sorted/deduplicated `["example","other"]`), `CreateAgent`, `PublishAgent`, `SelectConfig`, `UpdateAgent`, and `ResolveAgent` (`agent_id` and `system`) with exit code `0` and valid JSON output.
  - Verifies non-zero exit for unknown method (`NoSuchMethod`), missing method arg, oversized stdin (`>131072` bytes), and duplicate create gRPC error (`AlreadyExists: Agent already exists`).
  - Verifies Kratos HTTP endpoints: `GET /healthz` (`200`), `GET /readyz` (`200`), `GET /v1/agents` (`200`), `GET /v1/resolve?agent_id=ops` (`200`), `GET /v1/resolve?system=billing` (`200`), and oversized HTTP `POST /v1/agents` body rejection (`413` or `400`).
  - Verifies clean exit (`0`) on `SIGTERM` and Unix socket file removal.
- **`TestServerAliasServesResolveAgent`** — **PASS**
  - Verifies backward-compatible `bin/server` alias starts, creates/publishes/resolves over Unix socket, exits cleanly on `SIGTERM`, and removes the socket file.

---

## Live PostgreSQL Integration Gate (`tests/integration/postgres_test.go`)

- **`TestPostgresEndToEnd`** — **SKIP**
  - Reason: `Set TEST_DATABASE_URL to run live PostgreSQL integration tests` (no PostgreSQL daemon available on this host).
  - Test creates an isolated `test_<hex>` schema, applies `migrations/001_registry.sql` and `migrations/002_registry_hardening.sql`, verifies `persistence.OpenPool` + `repository.NewPostgresRepository` + `bootstrap.Build`, exercises 8-goroutine concurrent `DraftAgent` edits (1 `OK`, 7 `ABORTED`), verifies rollback on invalid publish, restarts the Kratos app against the same schema to verify persistence, and drops the temp schema in cleanup.

---

## Commands Executed & Exact Results

1. `gofmt -l tests/contract tests/integration && go vet ./tests/...` — **exit 0** (no formatting diffs, no vet warnings).
2. `go test -race ./...` — **exit 0** (all packages PASS, `tests/integration` skipped only `TestPostgresEndToEnd`).
3. `go test -race -cover ./...` — **exit 1** solely due to Go 1.26.0 toolchain lacking `covdata` for packages without `_test.go` files (`api/registry/v1`, `cmd/registry`, `cmd/registryctl`, `cmd/server`, `internal/bootstrap`, `registry_api`); all packages with tests passed with `-race`.
4. `go test -coverprofile=/tmp/registry.cover ./...` — **exit 0** (same `go: no such tool "covdata"` messages printed for testless packages).
5. `go test -coverpkg=./internal/...,./tests/... -coverprofile=/tmp/registry.cover ./internal/config ./internal/data/... ./internal/domain/agent ./internal/domain/errors ./internal/middleware ./internal/server ./internal/service/registry ./internal/transport/... ./tests/... && go tool cover -func=/tmp/registry.cover | tail -n 30 && rm -f /tmp/registry.cover` — **exit 0**, `total: (statements) 76.2%`.
6. `go test -json ./...` — **exit 0**, `TOTAL_TOP: pass=71 fail=0 skip=1`, `TOTAL_ALL_WITH_SUBTESTS: pass=192 fail=0 skip=1`.

---

## Findings, Risks & Follow-Ups

1. **`cmd/registryctl` gRPC error code format (informational)**:
   - `cmd/registryctl/main.go` prints `fmt.Errorf("%s: %s", st.Code(), st.Message())`, which produces Go's CamelCase `codes.Code.String()` (e.g., `AlreadyExists: Agent already exists`) rather than gRPC's canonical `UPPER_SNAKE_CASE` (`ALREADY_EXISTS: ...`). No production code was modified; noted for Architect awareness in case CLI consumers parse uppercase gRPC status names.
2. **Go 1.26.0 toolchain missing `covdata`**:
   - `/home/affu/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.26.0.linux-amd64/pkg/tool/linux_amd64` does not contain `covdata`, causing `go test -race -cover ./...` to exit `1` on packages without test files. Running `-cover` with explicit packages or `-coverpkg` avoids the issue.
3. **PostgreSQL live execution**:
   - Re-run `TEST_DATABASE_URL=postgres://... go test -v -race ./tests/integration -run TestPostgresEndToEnd` and `tests/test_registry.py` in CI/staging with a live PostgreSQL instance to close the live-DB verification gap (including `internal/data/persistence` coverage, currently `38.6%`).
4. **Additional unit test opportunities**:
   - `internal/transport/v1/service.go` currently has `54.1%` package coverage (`DraftAgent`, `UpdateAgent`, `RestoreVersion`, `ListAgents`, `ListVersions`, `SelectConfig` are 28.6%–33.3% covered in combined profile). Adding direct HTTP/gRPC tests for those v1 endpoints would raise transport coverage further.
5. **Test environment note (`t.TempDir()` permissions)**:
   - Under default umask `0002`, `t.TempDir()` creates `0775` directories, which `socket.Listen` correctly rejects. Tests place sockets inside a `sock/` subdirectory so `socket.Listen` creates and verifies the `0700` private directory.
