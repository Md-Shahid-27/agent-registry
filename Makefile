.PHONY: build test test-race vet lint generate migrate clean

PATH := $(HOME)/go/bin:$(PATH)
export PATH

build:
	go build -trimpath -o bin/migrate ./cmd/migrate
	go build -trimpath -o bin/registry ./cmd/registry
	go build -trimpath -o bin/server ./cmd/server
	go build -trimpath -o bin/registryctl ./cmd/registryctl

test: build
	go test ./...

test-race: build
	go test -race ./...

vet:
	go vet ./...

lint:
	golangci-lint run

generate:
	./generate.sh

migrate:
	go run ./cmd/migrate

clean:
	rm -rf bin/

.PHONY: generate-python
PYTHON ?= python3
generate-python:
	$(PYTHON) -m grpc_tools.protoc -I. --python_out=. --grpc_python_out=. registry_api/registry.proto
