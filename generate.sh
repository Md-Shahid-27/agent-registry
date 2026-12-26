#!/bin/sh
set -eu

# Require sqlc up front so generation cannot silently leave stale database code.
command -v sqlc >/dev/null 2>&1 || {
    echo 'Install sqlc v1.29.0 to regenerate PostgreSQL queries.' >&2
    exit 1
}

KRATOS_TP="$(go list -m -f '{{.Dir}}' github.com/go-kratos/kratos/v2)/third_party"
PROTOC_INC="${PROTOC_INC:-$HOME/.local/protoc/include}"

# 1. Regenerate backward-compatible agents.v1 Go bindings without altering the shared Python wire contract.
mapping='Mregistry_api/registry.proto=github.com/Md-Shahid-27/agent-registry/registry_api;api'
protoc -I. -I"$PROTOC_INC" \
    --go_out=. --go_opt=paths=source_relative --go_opt="$mapping" \
    --go-grpc_out=. --go-grpc_opt=paths=source_relative --go-grpc_opt="$mapping" \
    registry_api/registry.proto

# 2. Regenerate Kratos API v1 Go bindings (protobuf, gRPC, HTTP, errors).
protoc -I. -I"$KRATOS_TP" -I"$PROTOC_INC" \
    --go_out=. --go_opt=paths=source_relative \
    --go-grpc_out=. --go-grpc_opt=paths=source_relative \
    --go-http_out=. --go-http_opt=paths=source_relative \
    --go-errors_out=. --go-errors_opt=paths=source_relative \
    api/registry/v1/error_reason.proto \
    api/registry/v1/registry.proto \
    api/brain/v1/brain.proto

# 3. Regenerate the pgx persistence layer from migrations/ and sql/.
sqlc generate
