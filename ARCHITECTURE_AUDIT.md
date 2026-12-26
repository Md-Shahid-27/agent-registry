# Architecture Audit — `agent-registry`

**Date:** 2026-12-26 | **HEAD:** `cde50e0` (`main`)

## 1. Current Architecture Overview

- **Circular dependencies:** None (verified acyclic via `go list`).
- **Two coexisting Go stacks:**
  1. **v1 Clean Architecture (`agents.v1.AgentRegistry` & `agents.registry.v1.AgentRegistry`)**
     - `internal/domain/{errors,agent,registry}` (stdlib only)
     - `internal/service/registry` (application usecases, stdlib + domain only)
     - `internal/transport/{compat,v1,socket}` (protobuf/gRPC/HTTP adapters)
     - `internal/data/{cache,persistence,repository}` (`pgxpool` + `sqlc` + memory fake)
  2. **v2 Kratos Module Stack (`agents.brain.v1.BrainService`)**
     - `internal/biz/brain.go` (599 LOC: entity, port, usecase, secret validation, DLP scrub)
     - `internal/service/brain.go` (Kratos HTTP/gRPC adapter)
     - `internal/data/{data,brain}.go` (GORM + Postgres)
- **Legacy Python runtime (`registry/`):** Frozen SQLite prototype retained for `mcp-service` compatibility tests.

## 2. Public API Contracts (All Preserved)

1. `agents.v1.AgentRegistry` (11 RPCs, `registry_api/registry.proto`) — Unix/TCP gRPC.
2. `agents.registry.v1.AgentRegistry` (17 RPCs, `api/registry/v1/registry.proto`) — Unix/TCP gRPC + HTTP.
3. `agents.brain.v1.BrainService` (6 RPCs, `api/brain/v1/brain.proto`) — Unix/TCP gRPC + HTTP (`POST`, `PUT`, `PATCH`, `GET`, `List`, `PATCH .../discard`; no `DELETE`).

## 3. Architectural Strengths

- Zero circular imports; pure stdlib domain layer in v1.
- Fail-closed network auth with constant-time comparison and TLS enforcement off loopback.
- Private Unix socket permissions (`0700` dir, `0600` socket) in Go.
- Safe logging middleware that omits prompts/payloads/DSNs.
- Clean baseline: `gofmt`, `go vet`, `golangci-lint`, and `make test-race` all pass.

## 4. Major Structural Issues Discovered

1. **Dual Postgres pools (`P1`):** `bootstrap.Build` opens both `pgxpool` (16 conns) and GORM `*sql.DB` (16 conns) against the same DSN, doubling connections (32) and leaving GORM unchecked by `/readyz`.
2. **Broken `memory` mode parity & missing v2 startup schema check (`P0`):** `BrainService` is skipped when `storage.driver=memory`, and `persistence.VerifySchema` ignores `brains` / `registry_v2_audit` in `postgres` mode.
3. **Secret validation/scrubbing gaps in `Brain` (`P1`):** `auth_key_ref` unchecked/unscrubbed; quoted header values and `-U`/`--proxy-user`/`--oauth2-bearer` in `curl_template` bypass regex; `isPlaceholder` accepts arbitrary `$...` prefixes; `scrubBrain` uses `map[string]string` for `headers_json` (silently skipping non-string entries) and percent-encodes `$VAR` via `q.Encode()`.
4. **`Put`/`Patch` concurrency & error-mapping bugs (`P1`):** Missing `FOR UPDATE` row lock, unmapped `WriteAudit` / trailing `First` errors (returning `500` instead of `404`), double `SELECT`-after-`UPDATE`, missing `nil` guards, missing `context.Canceled`/`DeadlineExceeded` mapping, and `Put` missing `TimeoutSeconds` default.
5. **Security gaps in `server`, `config`, `scripts`, and `registry/` (`P1`–`P2`):** HTTP server lacks Slowloris timeouts (`ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`, `IdleTimeout`); double timeout (`khttp.Timeout` + `middleware.Timeout`); `HEAD` requires Admin instead of Read token; gRPC stream interceptor omits `WithActor`; token compare length leak; `DatabaseURL` missing `json:"-"` / `String()` redaction; `scripts/import_sqlite.py` passes DSN in `argv`; `registry/server.py` `start()` omits `umask`/lstat/ownership checks.
6. **Testing & CI gaps (`P1`–`P2`):** Zero unit/integration tests for `internal/biz`, `internal/data`, `internal/service`; `generate.sh` omits `api/brain/v1/brain.proto`; CI omits `golangci-lint`; short-socket test paths can exceed Linux 108-byte `sun_path` limit; `server_test.go` omits auth header on `/v1/resolve`.
7. **Minor dead code & duplication (`P3`):** Unused `agent.Patch` struct, unused `privateListener` wrapper, unused `"log"` import in `middleware.go`, `memoryTx.AdvanceHead` returns `FailedPrecondition` instead of `ResourceExhausted`, missing `req == nil` guards in `transport/v1/lifecycle.go`, `cmd/migrate` drops connect error cause.
