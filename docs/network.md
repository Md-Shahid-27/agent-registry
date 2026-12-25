# Registry network access

The registry listens on a private Unix socket by default. Processes with access to that socket have full registry permissions. Existing local clients continue using `AGENT_REGISTRY_SOCKET`. Restrict access to the registry's OS account accordingly.

## Optional listeners

Configure either or both of `REGISTRY_HTTP_ADDR` and `REGISTRY_GRPC_ADDR`. Setting an address enables its listener. Network listeners require at least one bearer credential supplied through the environment. Omitting a credential disables its role. Restart the registry after rotating credentials or certificates.

| Variable | Permissions |
| --- | --- |
| `REGISTRY_READ_TOKEN` | Read agents (including drafts, prompts and tool grants), models and version history, compare versions, read audit and lifecycle state, resolve published configurations and scrape metrics |
| `REGISTRY_ADMIN_TOKEN` | All reads and writes, including publication and system selection, plus gRPC diagnostics |

Both tokens must be distinct when set. Use independent, randomly generated secrets of 32–256 URL-unreserved characters (letters, digits, period, underscore, hyphen or tilde). Keep secrets in a secret manager. Tokens authorize access across all agents and systems in this registry.

HTTP clients send `Authorization: Bearer <token>`. TCP gRPC clients send `authorization` metadata with the same value. Missing, invalid and duplicate credentials return HTTP 401 or gRPC UNAUTHENTICATED. Reader writes return HTTP 403 or gRPC PERMISSION_DENIED. HTTP probes `/healthz` and `/readyz` accept unauthenticated GET and HEAD requests.

## Transport security

The registry allows plaintext only for literal loopback IP addresses such as `127.0.0.1` or `[::1]`. For other binds, including wildcard addresses and hostnames, configure a certificate chain and private key. Both listeners use the same certificate. Supplying TLS files also enables TLS on loopback. Clients must trust the issuing CA and verify the server name. This is server-side TLS with bearer authentication. Deployments requiring client certificates can terminate mutual TLS at a trusted proxy.

| Environment variable | YAML key |
| --- | --- |
| `REGISTRY_TLS_CERT_FILE` | `server.tls_cert_file` |
| `REGISTRY_TLS_KEY_FILE` | `server.tls_key_file` |

## Local read-only example

Run this example in a development shell using a fresh temporary credential. The in-memory storage driver discards data when the server exits.

```sh
export REGISTRY_STORAGE_DRIVER=memory
export AGENT_MODELS=example
export REGISTRY_HTTP_ADDR=127.0.0.1:8080
export REGISTRY_READ_TOKEN="$(openssl rand -hex 32)"
./bin/registry &
registry_pid=$!
curl --retry 3 --retry-connrefused --fail \
  --header "Authorization: Bearer $REGISTRY_READ_TOKEN" \
  http://127.0.0.1:8080/v1/models
kill "$registry_pid"
```
