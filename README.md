# agent-registry

Agent Registry by Shahid and Suresh — refactored into a modular **Go + Kratos v2** microservice with full backward compatibility for `agents.v1.AgentRegistry` over private Unix sockets and PostgreSQL storage.

See [docs/architecture/overview.md](docs/architecture/overview.md) and [docs/refactor/MASTER_TRACKER.md](docs/refactor/MASTER_TRACKER.md) for architecture details, ADRs, and refactoring checkpoints.

See [agent lifecycle and execution policy](docs/lifecycle.md) for the migration order, archive and audit APIs, named provider profiles, tool budgets and metrics.

## Quick Start (Go + Kratos)

Build the binaries (`bin/migrate`, `bin/registry`, `bin/server`, `bin/registryctl`):

```sh
make build
```

Run tests, race detector, vet, and linter:

```sh
make test
make test-race
make vet
make lint
```

### Run with PostgreSQL (Production / Staging)

Apply migrations and start the server:

```sh
export DATABASE_URL="postgres://user:pass@localhost:5432/agent-studio?sslmode=disable"
export AGENT_MODELS="example-model,second-model"
export AGENT_REGISTRY_SOCKET="$PWD/run/agent-registry.sock"
make migrate
./bin/registry
```

`make migrate` runs the same embedded scripts as `bin/migrate`. PostgreSQL serializes migration runs and stores SHA-256 checksums in `registry_migrations`. Existing 001 installations are recognized by column layout and primary keys. Verify constraints and indexes before upgrading a manually modified database. Add new numbered SQL files instead of editing applied scripts.

`bin/server` is maintained as a backward-compatible alias invoking the exact same Kratos composition root as `bin/registry`.

### Run Locally with In-Memory Storage (Development)

```sh
export REGISTRY_STORAGE_DRIVER=memory
export AGENT_MODELS="example-model,second-model"
export AGENT_REGISTRY_SOCKET="$PWD/run/agent-registry.sock"
# Optional. Configure credentials first, as described in docs/network.md.
# export REGISTRY_HTTP_ADDR="127.0.0.1:8080"   # optional Kratos HTTP API + /healthz + /readyz
./bin/registry
```

### Configuration

[configs/config.example.yaml](configs/config.example.yaml) documents the built-in defaults. Copy it to the ignored `configs/config.yaml` in the registry working directory for local overrides. Set `AGENT_REGISTRY_CONFIG` to select a different file. Environment variables override YAML values. Set `catalog.models` to the model IDs your worker can serve. Keep provider credentials in the model worker and use only key references in brain records.

| Variable | Purpose | Default |
|---|---|---|
| `DATABASE_URL` | PostgreSQL DSN (required when `storage.driver=postgres`) | `""` |
| `REGISTRY_STORAGE_DRIVER` | `postgres` or `memory` | `postgres` |
| `AGENT_REGISTRY_SOCKET` | Private Unix socket path (`0700` dir, `0600` socket) | `run/agent-registry.sock` |
| `AGENT_MODELS` | Comma-separated allowed model IDs (empty denies all models by default) | `""` |
| `REGISTRY_ALLOW_UNRESTRICTED_MODELS` | Set to `true` to permit any valid model when the allowlist is empty | `false` |
| `REGISTRY_HTTP_ADDR` | Enables Kratos HTTP server on address (e.g. `127.0.0.1:8080`) | disabled |
| `REGISTRY_GRPC_ADDR` | Enables optional TCP gRPC listener | disabled |
| `REGISTRY_LOG_LEVEL` | `debug`, `info`, `warn`, `error` | `info` |
| `REGISTRY_LOG_FORMAT` | `json` or `text` | `json` |

## API Surfaces

1. **Backward-compatible gRPC (`agents.v1.AgentRegistry`)** — defined in [registry_api/registry.proto](registry_api/registry.proto) and served on `AGENT_REGISTRY_SOCKET` for `agent-service` and `bin/registryctl`.
2. **Kratos v1 gRPC & HTTP (`agents.registry.v1.AgentRegistry`)** — defined in [api/registry/v1/registry.proto](api/registry/v1/registry.proto) with RESTful HTTP transcoding and structured errors ([error_reason.proto](api/registry/v1/error_reason.proto)):
   - `POST /v1/agents` (`CreateAgent`)
   - `POST /v1/agents/{agent_id}/versions/{source_version}:clone` creates a draft with `{"target_agent_id":"copy"}`. Add `"copy_access":true` to retain grants.
   - `GET /v1/agents/{agent_id}/compare?from_version=1&to_version=2` returns changed configuration field names.
   - `POST /v1/agents/{agent_id}/drafts` (`DraftAgent`)
   - `PATCH /v1/agents/{agent_id}` (`UpdateAgent`)
   - `POST /v1/agents/{agent_id}/versions/{source_version}:restore` (`RestoreVersion`)
   - `POST /v1/agents/{agent_id}/versions/{version}:publish` (`PublishAgent`)
   - `GET /v1/agents/{agent_id}` and `GET /v1/agents/{agent_id}/versions/{version}` (`GetAgent`)
   - `GET /v1/agents` (`ListAgents`)
   - `GET /v1/agents/{agent_id}/versions` (`ListVersions`)
   - `GET /v1/models` (`ListModels`)
   - `PUT /v1/systems/{system}/selection` (`SelectConfig`)
   - `GET /v1/resolve?agent_id=...` or `GET /v1/resolve?system=...` (`ResolveAgent`)
   - `GET /healthz` and `GET /readyz`
3. **v2 Brain API (`agents.brain.v1.BrainService`)** — defined in [api/brain/v1/brain.proto](api/brain/v1/brain.proto), backed by GORM over the shared PostgreSQL pool (plus `MemoryBrainRepo` when `REGISTRY_STORAGE_DRIVER=memory`), audited in `registry_v2_audit`:
   - `POST /v1/brains` (`CreateBrain`)
   - `PUT /v1/brains/{id}` (`PutBrain`)
   - `PATCH /v1/brains/{id}` (`PatchBrain`, optional fields)
   - `GET /v1/brains/{id}` (`GetBrain`)
   - `GET /v1/brains` (`ListBrains`)
   - `PATCH /v1/brains/{id}/discard` (`DiscardBrain`, soft-delete `discarded = 'Y'`; returns `409` if in use by an active agent/draft; no `DELETE` endpoint)

### CLI (`bin/registryctl`)

```sh
echo '{}' | ./bin/registryctl ListModels
./bin/registryctl CreateAgent < examples/create.json
echo '{"agent_id":"ops","version":1}' | ./bin/registryctl GetAgent
echo '{"agent_id":"ops","version":1}' | ./bin/registryctl PublishAgent
echo '{"system":"billing","agent_id":"ops","version":1}' | ./bin/registryctl SelectConfig
./bin/registryctl UpdateAgent < examples/update.json
echo '{"agent_id":"ops"}' | ./bin/registryctl ResolveAgent
echo '{"system":"billing"}' | ./bin/registryctl ResolveAgent
```

## Protobuf & SQL Code Generation

```sh
make generate
```

Requires `protoc` (`v29+`), `protoc-gen-go`, `protoc-gen-go-grpc`, `protoc-gen-go-http`, and `protoc-gen-go-errors` on `PATH` along with `sqlc` v1.29.0.
For the shared Python runtime contract, install `grpcio-tools==1.86.1` in a development environment and run `make generate-python`. Keep the agent-service copy of `registry_api/registry.proto` and its Python bindings in sync when releasing changes.

## Migrating from Legacy SQLite

Use [scripts/import_sqlite.py](scripts/import_sqlite.py) to import an existing SQLite registry database into an empty, migrated PostgreSQL database:

```sh
export DATABASE_URL="postgres://user:pass@localhost:5432/agent-studio?sslmode=disable"
python3 scripts/import_sqlite.py path/to/agents.db
```

## Legacy Python Runtime

The Go registry is the runtime for the cross-service integration test. Python stubs under `registry_api/` support existing clients. The original Python/SQLite server is retained for legacy use only.

```sh
python3 -m venv .venv
.venv/bin/pip install -r requirements.lock
export AGENT_MODELS=example-model,second-model
export AGENT_REGISTRY_SOCKET="$PWD/run/agent-registry.sock"
.venv/bin/python -m registry.server
```

## Security Notes

- The local Unix socket assumes a single trusted OS identity (parent dir must be mode `0700`, non-symlink, owned by current UID; socket file is `0600`).
- See [network access](docs/network.md) for read and admin roles, token configuration and TLS requirements.
- Do not store secrets in system prompts or commit credentials in config files.
