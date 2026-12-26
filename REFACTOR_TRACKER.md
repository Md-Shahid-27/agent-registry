# Refactor Tracker — `agent-registry`

Baseline commit: `cde50e0` (`main`)
Refactor branch: `refactor/audit-cleanup`
Baseline validation: `gofmt` clean, `go vet ./...` pass, `golangci-lint run` pass, `make test-race` pass (14/14 packages; `tests/integration` 5.152s).

| ID | Module | Task | Agent | Priority | Status | Validation |
|---|---|---|---|---|---|---|
| R001 | Core | Repository discovery & baseline metrics/tests | Agent 1 | P1 | COMPLETED | Passed |
| R002 | Code Quality | Dead code, duplication, error-handling audit | Agent 2 | P2 | COMPLETED | Passed |
| R003 | Architecture | Layering, coupling, API contract audit | Agent 3 | P1 | COMPLETED | Passed |
| R004 | Perf/Security | Security & performance audit | Agent 4/5 | P1 | COMPLETED | Passed |
| R005 | Testing | Coverage, flakiness, CI parity audit | Agent 6 | P1 | COMPLETED | Passed |
| R006 | Brain / Biz | Fix secret validation & scrubbing bypasses (`auth_key_ref`, quoted headers, `-U`/`--oauth2-bearer`, strict placeholder regex, `map[string]any` header scrubbing, non-mutating URL scrub, field/depth limits, `Put` timeout default) | Agent 7 | P1 | COMPLETED | Passed |
| R007 | Brain / Data | Single shared pool via `stdlib.OpenDBFromPool(pool)`, `VerifyV2Schema`, `FOR UPDATE` + `clause.Returning{}` in `Put`/`Patch`, `EXISTS` in `Discard`, map `WriteAudit`/trailing errors, in-memory `BrainRepo` for `memory` mode | Agent 7 | P0 | COMPLETED | Passed |
| R008 | Brain / Service | Add `nil` request guards, map `context.Canceled`/`DeadlineExceeded`, log unexpected DB errors, validate JSON-object `default_params` | Agent 7 | P1 | COMPLETED | Passed |
| R009 | Server / Auth | Allow `HEAD` as read-only, propagate `actor` in gRPC stream interceptor, constant-time SHA-256 token compare, set HTTP `ReadHeaderTimeout`/`ReadTimeout`/`WriteTimeout`/`IdleTimeout`, remove double HTTP timeout, guard `nil` `metrics`, coalesce `/readyz` ping, `MaxConcurrentStreams` | Agent 7 | P1 | COMPLETED | Passed |
| R010 | Config | Redact `StorageConfig.DatabaseURL` (`json:"-"` + `String()`/`GoString()`) | Agent 7 | P2 | COMPLETED | Passed |
| R011 | Legacy / Transport | Fix `memoryTx.AdvanceHead` error code (`ResourceExhausted`), add `req == nil` guards in `transport/v1/lifecycle.go`, sanitize `cmd/migrate` connect error, remove dead `Patch` struct, `privateListener`, and unused `"log"` import in `middleware.go` | Agent 7 | P2 | COMPLETED | Passed |
| R012 | Python / Scripts | Fix `scripts/import_sqlite.py` (no DSN in `argv`, explicit columns, arg validation) & `registry/server.py` (harden `start()` umask/lstat/ownership, catch unexpected exceptions) & `registry/store.py` (`0600` DB perms, WAL mode) | Agent 7 | P1 | COMPLETED | Passed |
| R013 | Build / CI | Add `api/brain/v1/brain.proto` to `generate.sh`; add `golangci-lint` to CI; add `migrations/005_brain_indexes.sql` (`idx_brains_created_active`) | Agent 7 | P2 | COMPLETED | Passed |
| R014 | Testing | Fix `auth_test.go` readiness sync & `server_test.go` auth header on `/v1/resolve` (short socket temp dirs noted as `$TMPDIR`-dependent — passed under default `/tmp`) | Agent 6 | P1 | COMPLETED | Passed |
| R015 | Review | Independent review of all diffs & regression verification (3 blocking + 4 advisory items fixed) | Agent 8 | P1 | COMPLETED | Passed |
| R016 | Docs | Update `README.md`, tracker docs, and final refactor report | Lead | P3 | COMPLETED | Passed |

## Checkpoints
- **Checkpoint 1 (Discovery):** COMPLETED
- **Checkpoint 2 (Full Audit & Technical Debt):** COMPLETED
- **Checkpoint 3 (Refactoring Plan Approved by Lead):** COMPLETED
- **Checkpoint 4 (Core Modules Refactored & Validated):** COMPLETED (`gofmt`, `go build`, `go vet`, `golangci-lint` clean)
- **Checkpoint 5 (Remaining Modules Refactored & Validated):** COMPLETED
- **Checkpoint 6 (Independent Code Review):** COMPLETED (3 blocking + 4 advisory fixes applied)
- **Checkpoint 7 (Full Regression Testing):** COMPLETED (`gofmt`, `py_compile`, `go vet`, `golangci-lint`, `make test-race`, live `agent-studio` Postgres + `memory` mode all passed)
- **Checkpoint 8 (Final Report Delivered):** COMPLETED
