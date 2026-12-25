# Performance & Security Review (`CP-07`)

**Repository:** `/home/affu/Affu Space/agent-registry`  
**Reviewer:** Agent 7 (Performance & Security Engineer)  
**Scope:** Read-only code audit, static analysis (`golangci-lint`, `go vet`, `gofmt`), race detection (`go test -race`), hot-path/allocation analysis, concurrency review, and security boundary audit.  
**Production/test source files modified:** None (recommendations only).

---

## Executive Summary

| Severity | Security | Performance & Concurrency | Static Analysis |
|---|---|---|---|
| **CRITICAL** | 0 | 0 | 0 |
| **HIGH** | 1 | 0 | 0 |
| **MEDIUM** | 3 | 2 | 0 |
| **LOW** | 7 | 7 | 2 |
| **INFO** | 1 (verified controls) | 1 (verified controls) | 0 |

Overall posture is **strong for the primary single-trust-domain Unix socket deployment**: zero data races under `-race`, pure RE2 regex validation, parameterized SQL throughout, hardened `0700`/`0600` socket creation with `Lstat`/UID checks, payload-safe middleware logging, DSN redaction, and explicit `MaxRecvMsgBytes` limits. The main gaps to address before any network-exposed or high-throughput deployment are:

1. **HIGH (`SEC-001`)**: No runtime warning or guard against enabling unauthenticated plaintext TCP HTTP/gRPC on non-loopback addresses (e.g., `REGISTRY_HTTP_ADDR=0.0.0.0:8080`).
2. **MEDIUM (`SEC-002`)**: Database credentials exposed via process argv (`psql -d <url>`) in `scripts/import_sqlite.py` and `Makefile`.
3. **MEDIUM (`PERF-001`)**: Hot-path `s.models.List()` slice copy + linear `slices.Contains` scan on every `Resolve`, `Create`, `Draft`, `Update`, `Restore`, `Publish`, and `SelectConfig` call despite `ModelCatalog` already providing a lock-free, zero-alloc $O(\log N)$ `Contains()` method.
4. **MEDIUM (`SEC-003`)**: Concurrent same-UID startup TOCTOU race between stale-socket removal and `net.Listen` in `internal/transport/socket/socket.go`.
5. **MEDIUM (`SEC-004`)**: HTTP server fallback body size mismatch (`1 MiB` vs `128 KiB`) and missing explicit `ReadHeaderTimeout`/`IdleTimeout`/`MaxHeaderBytes`.

---

## Verification & Tooling Results

All commands executed against `/home/affu/Affu Space/agent-registry` on 2026-12-25.

### 1. Race Detector (`PATH="/home/affu/go/bin:$PATH" go test -race -count=1 ./...`)
**Result:** PASS (exit code `0`, zero data races).

```text
?   	github.com/Md-Shahid-27/agent-registry/api/registry/v1	[no test files]
?   	github.com/Md-Shahid-27/agent-registry/cmd/registry	[no test files]
?   	github.com/Md-Shahid-27/agent-registry/cmd/registryctl	[no test files]
?   	github.com/Md-Shahid-27/agent-registry/cmd/server	[no test files]
?   	github.com/Md-Shahid-27/agent-registry/internal/bootstrap	[no test files]
ok  	github.com/Md-Shahid-27/agent-registry/internal/config	1.067s
ok  	github.com/Md-Shahid-27/agent-registry/internal/data/cache	1.066s
ok  	github.com/Md-Shahid-27/agent-registry/internal/data/persistence	1.030s
ok  	github.com/Md-Shahid-27/agent-registry/internal/data/repository	1.031s
ok  	github.com/Md-Shahid-27/agent-registry/internal/domain/agent	1.055s
ok  	github.com/Md-Shahid-27/agent-registry/internal/domain/errors	1.034s
?   	github.com/Md-Shahid-27/agent-registry/internal/domain/registry	[no test files]
ok  	github.com/Md-Shahid-27/agent-registry/internal/middleware	1.020s
ok  	github.com/Md-Shahid-27/agent-registry/internal/server	1.065s
ok  	github.com/Md-Shahid-27/agent-registry/internal/service/registry	1.033s
ok  	github.com/Md-Shahid-27/agent-registry/internal/transport/compat	1.048s
ok  	github.com/Md-Shahid-27/agent-registry/internal/transport/socket	1.034s
ok  	github.com/Md-Shahid-27/agent-registry/internal/transport/v1	1.027s
?   	github.com/Md-Shahid-27/agent-registry/registry_api	[no test files]
```

### 2. Static Analysis (`PATH="/home/affu/go/bin:$PATH" golangci-lint run`)
**Result:** 2 findings (exit code `1`, duration `56s`).

```text
internal/config/config.go:141:15: Error return value of `f.Close` is not checked (errcheck)
	defer f.Close()
	             ^
internal/data/repository/memory.go:275:36: S1016: should convert target (type pinTarget) to revisionKey instead of using struct literal (gosimple)
	rev, ok := r.lookupRevisionLocked(revisionKey{agentID: target.agentID, version: target.version}, revOverlay)
	                                  ^
```

### 3. Vet, Format & Vulnerability Check (`go vet ./... && gofmt -l cmd internal api/registry/v1 && which govulncheck`)
**Result:** PASS (exit code `0`, empty output; `govulncheck` is not installed on this host).

### 4. Benchmark Note
No `testing.B` benchmark files exist in the repository. Because this review is strictly scoped to writing `docs/refactor/performance-security-review.md` without modifying or adding source/test files in the repo (and Go prevents external scratch modules from importing `internal/*`), **no benchmark numbers are reported or fabricated**. Section 4 below lists the exact hot-path code findings and recommended `Benchmark*` suite for `tests/` (Agent 6 / Architect).

---

## Security Audit Findings

### `SEC-001` — **HIGH**: Unauthenticated TCP HTTP & gRPC Expose Write APIs Without Non-Loopback Warning or TLS/Authn
- **Location:**
  - `internal/config/config.go:164-171` (`REGISTRY_HTTP_ADDR` / `REGISTRY_GRPC_ADDR` silently enable TCP listeners)
  - `internal/config/config.go:196-205, 255-263` (`validateAddr` only validates `net.SplitHostPort`)
  - `internal/bootstrap/bootstrap.go:154-166` (no TLS credentials, no authn/authz middleware, no warning for non-loopback binds)
- **Risk:** Defaults are safe (`enabled: false`, `127.0.0.1` in `configs/config.yaml:20-27` and `internal/config/config.go:79-86`). However, setting `REGISTRY_HTTP_ADDR=0.0.0.0:8080` or `REGISTRY_GRPC_ADDR=:9090` silently exposes full plaintext read/write control (`CreateAgent`, `DraftAgent`, `UpdateAgent`, `PublishAgent`, `SelectConfig`) to the network with zero authentication or authorization.
- **Recommended Fix:**
  1. In `bootstrap.Build`, parse `host` via `net.SplitHostPort` and emit a prominent `slogger.Warn` whenever `http.enabled` or `grpc.enabled` binds to a non-loopback IP (or wildcard `""` / `0.0.0.0` / `::`).
  2. For pre-production/production network exposure, require an explicit opt-in flag (`allow_insecure_network: true`) or reject non-loopback binds unless TLS/mTLS + authentication/RBAC middleware are configured.
  3. Document the trust-domain requirement explicitly: Unix socket relies solely on OS UID (`0700` dir / `0600` socket); TCP listeners require mTLS or bearer/OIDC authn + per-agent/system authz before multi-tenant use.

### `SEC-002` — **MEDIUM**: PostgreSQL DSN Credentials Exposed on Process Command Line (`psql -d <url>`)
- **Location:**
  - `scripts/import_sqlite.py:50-54`
  - `Makefile:28-29`
- **Detail:** Both call `psql -d <DATABASE_URL> ...`. Any local user with access to `ps aux` or `/proc/<pid>/cmdline` can read database usernames and passwords while importing or migrating.
- **Recommended Fix:** Parse `DATABASE_URL` and pass the password via the `PGPASSWORD` environment variable (or a `0600` `.pgpass` file via `PGPASSFILE`), stripping userinfo/password from the URI or using libpq `PGHOST`/`PGPORT`/`PGDATABASE`/`PGUSER` environment variables.

### `SEC-003` — **MEDIUM**: Same-UID Startup TOCTOU Race in Unix Socket Setup
- **Location:** `internal/transport/socket/socket.go:56-77, 103-130`
- **Detail:** Existing protections are strong: parent dir is created `0700`, verified via `os.Lstat` (rejecting symlinks and non-directories), owner UID checked against `os.Getuid()`, group/other mode bits rejected (`Perm()&0o077 != 0`), and `prepareSocketPath` rejects non-socket files before probing `ECONNREFUSED`. Because the directory is `0700`, other UIDs cannot access the socket during the `net.Listen` → `os.Chmod(0600)` window.
- **Remaining edge cases:**
  - Two processes running under the **same UID** starting simultaneously can both observe `ECONNREFUSED` in `prepareSocketPath` and race `os.Remove` ↔ `net.Listen`, potentially unlinking the live listener's socket path.
  - Ancestor directories above `filepath.Dir(absPath)` are not checked (standard Unix caveat; operators should place socket dirs under a trusted parent, not a world-writable root without sticky bit).
  - Using `syscall.Umask` to close the `net.Listen`→`os.Chmod` window is *not* recommended in Go because umask is process-global and racy; the `0700` dir + immediate `os.Chmod(0600)` pattern is the right Go trade-off.
- **Recommended Fix:** Acquire a non-blocking advisory lock (`syscall.Flock` on `absPath + ".lock"` opened `O_CREATE|O_RDWR` with `0600`) for the lifetime of the listener before calling `prepareSocketPath` and `net.Listen`.

### `SEC-004` — **MEDIUM**: HTTP Body Fallback Mismatch & Missing Explicit HTTP Server Timeouts
- **Location:** `internal/server/http.go:17, 27-37`
- **Detail:**
  - `defaultHTTPMaxBodyBytes = 1 << 20` (1 MiB) is 8× larger than `config.Default().Server.MaxRecvMsgBytes` (`131072`, 128 KiB). Callers constructing `NewHTTPServer` directly with zero `MaxRecvMsgBytes` receive a larger limit than intended.
  - `khttp.Server` sets `khttp.Timeout(cfg.RPCTimeout)` and `maxBodySizeFilter` (`http.MaxBytesReader`), but does not explicitly configure `ReadHeaderTimeout`, `IdleTimeout`, or `MaxHeaderBytes` on the underlying `net/http.Server` (slowloris hardening).
- **Recommended Fix:**
  1. Align `defaultHTTPMaxBodyBytes` to `131072` (128 KiB) or reference a shared constant.
  2. Configure the underlying HTTP server timeouts (`ReadHeaderTimeout: 2s`, `IdleTimeout: 60s`, `MaxHeaderBytes: 64 << 10`) if Kratos exposes the `*stdhttp.Server` field (`srv.Server`).

### `SEC-005` — **LOW**: Raw Wrapped Storage Error Text Written to Structured Server Logs
- **Location:**
  - `internal/service/registry/service.go:409` (`slog.String("error", err.Error())`)
  - `internal/data/repository/postgres.go:248` (`domerr.Wrap(..., err)`)
- **Detail:** Client-facing errors are properly sanitized (`internal/transport/compat/mapper.go:173-179`, `internal/transport/v1/mapper.go:185-190`). Server-side logs include the raw `err.Error()` string from `pgx`/`pgconn`, which on unexpected errors could include host/port/user metadata or rejected constraint values in `PgError.Detail`.
- **Recommended Fix:** In `logIfUnexpected`, log structured error class/code/reason (and `pgErr.Code` SQLSTATE when available) at `ERROR` level, and gate raw `err.Error()` behind `DEBUG` level if strict log hygiene is required.

### `SEC-006` — **LOW**: Unchecked `f.Close()` & `gosimple` Lint Findings
- **Location:**
  - `internal/config/config.go:141` (`defer f.Close()`, `errcheck`)
  - `internal/data/repository/memory.go:275` (`S1016` struct literal conversion)
- **Recommended Fix:**
  - `defer func() { _ = f.Close() }()` in `internal/config/config.go:141`.
  - `rev, ok := r.lookupRevisionLocked(revisionKey(target), revOverlay)` in `internal/data/repository/memory.go:275`.

### `SEC-007` — **LOW**: Unbounded YAML Config File Read & Unbounded `catalog.models` List Size
- **Location:** `internal/config/config.go:135-150`
- **Detail:** `decodeYAMLFile` correctly enables `dec.KnownFields(true)`, but reads without an `io.LimitReader` cap and does not check `catalog.models` length/element syntax at startup.
- **Recommended Fix:** Wrap `f` in `io.LimitReader(f, 1<<20)` (1 MiB) and optionally validate model IDs in `Config.Validate()` with a sane count limit.

### `SEC-008` — **LOW**: Minor Input/Error Handling Hardening in `scripts/import_sqlite.py`
- **Location:** `scripts/import_sqlite.py:17-20, 39`
- **Detail:** Hex encoding (`convert_from(decode('<hex>','hex'),'UTF8')`) at lines 11-13 safely prevents SQL injection even for arbitrary bytes/quotes. However, missing `sys.argv[1]` or `DATABASE_URL` raises raw tracebacks, `config.hex()` assumes non-NULL bytes, and `int(latest)`/`int(version)` are not range-checked in Python before SQL generation (PostgreSQL `CHECK` constraints enforce range at insert time).
- **Recommended Fix:** Add explicit CLI argument/env validation, assert `isinstance(config, (bytes, bytearray))`, and validate `1 <= v <= 4294967295`.

### `SEC-009` — **LOW**: Missing gRPC Stream & Keepalive Bounds
- **Location:** `internal/server/grpc.go:60-68`
- **Detail:** `stdgrpc.MaxRecvMsgSize(cfg.MaxRecvMsgBytes)` is properly configured, but `stdgrpc.MaxConcurrentStreams` and server keepalive enforcement are left at library defaults.
- **Recommended Fix:** Set explicit `stdgrpc.MaxConcurrentStreams(128)` (or configurable value) and `stdgrpc.KeepaliveEnforcementPolicy` if TCP gRPC is enabled.

### `SEC-010` — **LOW**: Unvalidated `after_id` Cursor Length in `ListAgents`
- **Location:** `internal/service/registry/service.go:250-261`
- **Detail:** `Limit` is strictly capped at `<= 100`, and `AfterID` is parameterized in SQL (zero SQL injection risk), but `AfterID` itself has no length cap (up to ~128 KiB request payload).
- **Recommended Fix:** Reject `len(in.AfterID) > 63` (or non-printable / oversized strings) if cursor must represent valid agent ID prefixes.

### `SEC-011` — **LOW**: `selections` Column Collation Alignment Note
- **Location:** `migrations/001_registry.sql:16-21`, `migrations/002_registry_hardening.sql:9-25`
- **Detail:** `agent_heads.agent_id` and `revisions.agent_id` use `COLLATE "C"`, while `selections.system` and `selections.agent_id` inherit the database default collation. Already documented as a non-destructive audit query in `002_registry_hardening.sql`.
- **Recommended Fix:** Verify production databases use `C` collation on `selections` (or schedule a maintenance migration as noted in `002_registry_hardening.sql`).

### `SEC-012` — **INFO**: Verified Security Controls (No Defect Found)
- **RE2 / ReDoS Immunity:** All 4 patterns in `internal/domain/agent/entity.go:75-78` are anchored (`^...$`), bounded, and compiled by Go's linear-time RE2 engine.
- **Floating-Point & Numeric Bounds:** `internal/domain/agent/rules.go:55-68` rejects `NaN`, `±Inf`, and out-of-range values for `temperature`, `top_p`, `frequency_penalty`, and `presence_penalty`; integer budgets and counts (`MaxServers=16`, `MaxTotalTools=128`, `MaxPageLimit=100`, `MaxPromptRunes=16000` runes ≤ 64 KiB UTF-8 < 128 KiB wire cap) are enforced.
- **Unknown Protobuf Fields Dropped:** `compat/mapper.go:25-65`, `v1/mapper.go:25-65`, and `repository/codec.go:53-92` copy only explicit known fields.
- **Corrupt Stored Protobuf Handling:** `repository/codec.go:54-56, 95-97` maps unmarshal failures and out-of-range versions to `domerr.CodeDataLoss` (`ReasonDataCorrupt`).
- **SQL Parameterization:** All statements in `sql/registry.sql` and `internal/data/persistence/queries.go` use positional `$1, $2, $3` placeholders via `pgx/v5`.
- **DSN / Secret Redaction:** `internal/config/config.go:207-212` and `internal/data/persistence/postgres.go:94-97, 147-159` never echo `DATABASE_URL` or raw parse errors.
- **`registryctl` Input Cap:** `cmd/registryctl/main.go:22, 57-63` caps stdin at `131072` bytes via `io.LimitReader(stdin, maxRequestBytes+1)` with a `5s` timeout.
- **Payload-Safe Logging & Recovery:** `internal/middleware/middleware.go:30-49, 69-94` never logs prompts, configs, or tool lists (note: `Recovery` logs panic value `rerr` if code panics with a string).
- **Binary Hardening:** `Makefile:7-9` builds all binaries with `-trimpath`.
- **Zero-Value & `Access` Replacement Semantics:** `internal/domain/agent/rules.go:108-145` clears every masked field before copying present values, preserving explicit `0`/`0.0` pointers and preventing stale `access` grant leakage.
- **Resource & Goroutine Lifecycle:** `bootstrap.go:96-195` closes `pgxpool` in LIFO cleanup order and closes `unixLis` on TCP bind failure; `queries.go:258` defers `rows.Close()`; `postgres.go:64-71` closes `pool` on `Ping`/`VerifySchema` failure; `socket.go:70-74` closes and unlinks socket on `Chmod` failure; `registryctl/main.go:73` defers `conn.Close()`. (Minor note: once `unixGRPC` wraps `unixLis`, `unixLis` relies on `app.Kratos.Stop()` rather than `app.Close()` if a caller builds `App` and calls `Close()` without calling `Run()`.)

---

## Performance & Concurrency Findings

### `PERF-001` — **MEDIUM**: `s.models.List()` Copies Slice & Runs Linear Scan on Every Hot-Path RPC
- **Location:**
  - `internal/data/cache/model_catalog.go:47-55` (`List()` allocates and copies the entire slice)
  - `internal/service/registry/service.go:124, 154, 178, 199, 218, 296, 342` (called on `Create`, `Draft`, `Update`, `Restore`, `Publish`, `SelectConfig`, `Resolve`)
  - `internal/domain/agent/rules.go:42` (`slices.Contains(allowedModels, cfg.Model)` is $O(N)$ linear scan)
- **Impact:** `ModelCatalog` already provides a lock-free, zero-allocation $O(\log N)$ `Contains(model)` using `slices.BinarySearch` (`model_catalog.go:59-66`). Yet every `Resolve` (hot path called by `agent-service`) and write RPC allocates a copy of the catalog slice and linearly scans it.
- **Recommended Fix:** Add `agent.ValidateWith(cfg Configuration, allowModel func(string) bool) error` (or accept `domreg.ModelCatalog` via a minimal interface `func(string) bool`) and call `agent.ValidateWith(cfg, s.models.Contains)` in `internal/service/registry/service.go`. Keep `Validate(cfg, []string)` delegating to it for compatibility.

### `PERF-002` — **MEDIUM**: `FOR UPDATE` Row Lock Held During Validation & Allocations
- **Location:** `internal/service/registry/service.go:167-182` (`Update`), `:193-204` (`Restore`), `:213-222` (`Publish`), `:289-302` (`SelectConfig`)
- **Detail:** `Create` and `Draft` properly validate *before* opening a DB transaction. `Update`, `Restore`, `Publish`, and `SelectConfig` must read the current/source revision inside the transaction after `LockHead` to remain consistent, so validation inside the tx is necessary for correctness—but every extra heap allocation (`s.models.List()`, repeated `Clone()`, per-server `seen` maps) directly extends row-lock duration under single-agent write contention.
- **Recommended Fix:** Fixing `PERF-001`, `PERF-003`, and `PERF-004` minimizes critical-section CPU time inside `LockHead` transactions.

### `PERF-003` — **LOW**: Redundant Clones & Per-Server Map Allocations in `domain/agent`
- **Location:**
  - `internal/domain/agent/rules.go:73-97` (`Validate` creates `servers` map even when `len(cfg.Access) == 0`, and creates a new `seen` map inside the loop for each of up to 16 servers)
  - `internal/domain/agent/rules.go:109` (`ApplyPatch` allocates `mask := make(map[string]bool, ...)` for at most 13 fixed fields, and clones `current`)
  - `internal/service/registry/service.go:173-177` (`Update` calls `ApplyPatch` which clones `current`, then immediately calls `Normalize` which deep-clones the entire `Configuration` again)
- **Impact:** A single `Create` RPC performs 4–5 deep clones of `Access` slices and 5 optional scalar pointers (`configToDomain` → `Normalize` → `MemoryRepository.InsertDraft` → return clone → `revisionToProto`). `Update` adds an extra clone between `ApplyPatch` and `Normalize`.
- **Recommended Fix:**
  1. In `Validate`, return `nil` early when `len(cfg.Access) == 0`, and hoist/reuse a single `seen` map across servers using `clear(seen)` (cuts up to 15 map allocations per call).
  2. Replace `mask` map in `ApplyPatch` with a `uint16` bitmask (13 known fields fit easily in 16 bits — zero heap allocation).
  3. Add a `normalizeInPlace(cfg *Configuration)` helper so `ApplyPatch` / `Update` do not double-clone.

### `PERF-004` — **LOW**: RE2 Dispatch Used for Simple ASCII Character-Class Checks
- **Location:** `internal/domain/agent/entity.go:75-78`
- **Detail:** `identifierPattern`, `modelIDPattern`, `serverNamePattern`, and `toolNamePattern` are simple anchored ASCII character classes invoked on every agent ID, system name, model ID, server name, and up to 128 tools per `Validate`.
- **Recommended Fix:** Replace with small pure-Go ASCII byte loops (exact parity with RE2 ASCII classes, faster dispatch, zero regexp overhead).

### `PERF-005` — **LOW**: `MemoryRepository` Global Lock & $O(N)$ Revision Scans
- **Location:**
  - `internal/data/repository/memory.go:34` (single `sync.RWMutex` serializes writes across unrelated agents)
  - `internal/data/repository/memory.go:164-174` (`ListVersions` scans all revisions across all agents)
  - `internal/data/repository/memory.go:230-250` (`findRevisionLocked` with `version == 0` scans all revisions across all agents)
- **Detail:** Acceptable for dev/unit testing; do not extrapolate `MemoryRepository` multi-agent write throughput to PostgreSQL (which locks per `agent_heads` row).
- **Recommended Fix:** For large in-memory test suites, index revisions per agent (`map[string][]*agent.Revision`) or track `latestPublished map[string]uint32` to turn `version == 0` lookups into $O(1)$.

### `PERF-006` — **LOW**: Unconditional Slice Allocation in `slogAdapter.Log`
- **Location:** `internal/bootstrap/bootstrap.go:36-53`
- **Detail:** Allocates and copies `keyvals` into `attrs` before `slog.Logger` checks whether the target log level is enabled.
- **Recommended Fix:** Guard with `if !a.logger.Enabled(context.Background(), slogLevel) { return nil }` before formatting/logging, and pass `keyvals...` directly without copying.

### `PERF-007` — **LOW**: Unnecessary `ProtoReflect().Range` on `CreateAgent` and `DraftAgent`
- **Location:**
  - `internal/transport/compat/mapper.go:57-61` (called and discarded by `compat/service.go:32, 47`)
  - `internal/transport/v1/mapper.go:57-61` (called and discarded by `v1/service.go:32, 47`)
- **Detail:** `configToDomain` always allocates `present := make(map[string]bool)` and iterates all populated fields via `ProtoReflect().Range`, allocating string keys even when only `UpdateAgent` uses `present`.
- **Recommended Fix:** Split `configToDomain(src)` (direct field copy, no reflection/map) from `configToDomainWithPresence(src)` (used solely by `UpdateAgent`).

### `PERF-008` — **LOW**: Uncached `/readyz` Database Ping
- **Location:** `internal/server/http.go:70-82`
- **Detail:** Every `/readyz` request invokes `pool.Ping(ctx)` directly. Multiple frequent probes can add unnecessary DB round-trips.
- **Recommended Fix:** Optional 1-second TTL cache (or `singleflight`) wrapping `readyFn` if HTTP probes are enabled behind load balancers.

### `PERF-009` — **LOW**: Unnecessary Pointer Clones in `codec.go` & Dynamic Slice Growth in `scanRevisions`
- **Location:**
  - `internal/data/repository/codec.go:21-41` (`MarshalConfig` clones all 5 scalar pointers and `Tools` slices even though `pb` never escapes `proto.Marshal`)
  - `internal/data/persistence/queries.go:258-269` (`scanRevisions` starts with `var items []Revision` and reallocates up to `page_size`)
- **Recommended Fix:** Pass `cfg` scalar pointers directly into the transient `api.Configuration` struct in `MarshalConfig`, and pass `limit` capacity hint into `scanRevisions`.

### `PERF-010` — **INFO**: Verified Strong Performance & Concurrency Practices
- **Lock-Free Catalog:** `internal/data/cache/model_catalog.go` uses `atomic.Pointer[[]string]` with zero-alloc `Contains()` binary search.
- **Targeted SQL Queries:** `sql/registry.sql` splits `FindRevision` into 4 focused statements (`GetRevisionByVersion`, `GetLatestRevision`, `GetRevisionPublishedByVersion`, `GetLatestPublishedRevision`), preserving the `published_versions` partial index plan.
- **FK Coverage:** `migrations/002_registry_hardening.sql` adds `selections_agent_version_idx` on `selections(agent_id, version)`.
- **Pool Tuning:** `internal/data/persistence/postgres.go` explicitly sets `MaxConns=16`, `MinConns=2`, `MaxConnLifetime=30m`, `MaxConnIdleTime=5m`, `HealthCheckPeriod=30s`, `ConnectTimeout=5s`.
- **Deadline Preservation:** `internal/server/grpc.go:62` sets `kgrpc.Timeout(0)` so `middleware.Timeout` enforces the cap without lengthening shorter caller deadlines.
- **Startup-Only Socket Probe:** `internal/transport/socket/socket.go:118-120` runs `net.DialTimeout(..., 200ms)` once at startup, never on the RPC hot path.

---

## Recommended Benchmark Suite (for `tests/` in CP-08)

To quantify the impact of `PERF-001`, `PERF-003`, `PERF-004`, and `PERF-007` when benchmark files are added under `tests/` (or package `_test.go` files):

1. `BenchmarkResolveAgent_Compat` — end-to-end `compat.Service.ResolveAgent` over `MemoryRepository` (tracks `ns/op`, `B/op`, `allocs/op` before/after `PERF-001` & `PERF-007`).
2. `BenchmarkValidate_MaxAccess` — `agent.Validate` with 16 servers × 8 tools = 128 tools and a 20-model catalog (tracks `PERF-001`, `PERF-003`, `PERF-004`).
3. `BenchmarkApplyPatch_SingleField` — `agent.ApplyPatch` + `Normalize` for a single scalar field (`temperature: 0.0`) (tracks `PERF-003` bitmask + in-place normalize).
4. `BenchmarkMarshalUnmarshalConfig` — `repository.MarshalConfig` + `UnmarshalConfig` round-trip on a typical configuration (tracks `PERF-009`).
5. `BenchmarkModelCatalog_Contains` — parallel `b.RunParallel` on `cache.ModelCatalog.Contains` vs `List` (confirms zero-alloc lock-free reads).
