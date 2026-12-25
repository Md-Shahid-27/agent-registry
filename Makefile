.PHONY: build test test-race vet lint generate migrate clean

PATH := $(HOME)/go/bin:$(PATH)
export PATH

build:
	go build -trimpath -o bin/registry ./cmd/registry
	go build -trimpath -o bin/server ./cmd/server
	go build -trimpath -o bin/registryctl ./cmd/registryctl

test:
	go test ./...

test-race:
	go test -race ./...

vet:
	go vet ./...

lint:
	golangci-lint run

generate:
	./generate.sh

migrate:
	@test -n "$$DATABASE_URL" || (echo 'Set DATABASE_URL' >&2; exit 1)
	@psql -d "$$DATABASE_URL" -X -v ON_ERROR_STOP=1 --single-transaction -f migrations/001_registry.sql
	@psql -d "$$DATABASE_URL" -X -v ON_ERROR_STOP=1 --single-transaction -f migrations/002_registry_hardening.sql

clean:
	rm -rf bin/
