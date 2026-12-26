package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDefaultMatchesExpectedValues(t *testing.T) {
	cfg := Default()

	if cfg.Server.UnixSocket != "run/agent-registry.sock" {
		t.Fatalf("UnixSocket = %q, want run/agent-registry.sock", cfg.Server.UnixSocket)
	}
	if cfg.Server.MaxRecvMsgBytes != 131072 {
		t.Fatalf("MaxRecvMsgBytes = %d, want 131072", cfg.Server.MaxRecvMsgBytes)
	}
	if cfg.Server.RPCTimeout != 5*time.Second {
		t.Fatalf("RPCTimeout = %v, want 5s", cfg.Server.RPCTimeout)
	}
	if cfg.Server.StopTimeout != 5*time.Second {
		t.Fatalf("StopTimeout = %v, want 5s", cfg.Server.StopTimeout)
	}
	if cfg.Server.HTTP.Enabled || cfg.Server.HTTP.Addr != "127.0.0.1:8080" {
		t.Fatalf("HTTP = %+v, want disabled 127.0.0.1:8080", cfg.Server.HTTP)
	}
	if cfg.Server.GRPC.Enabled || cfg.Server.GRPC.Addr != "127.0.0.1:9090" {
		t.Fatalf("GRPC = %+v, want disabled 127.0.0.1:9090", cfg.Server.GRPC)
	}
	if cfg.Storage.Driver != DriverPostgres {
		t.Fatalf("Driver = %q, want postgres", cfg.Storage.Driver)
	}
	if cfg.Storage.DatabaseURL != "" {
		t.Fatalf("DatabaseURL = %q, want empty", cfg.Storage.DatabaseURL)
	}
	if cfg.Storage.MaxConns != 16 || cfg.Storage.MinConns != 2 {
		t.Fatalf("pool conns = %d/%d, want 16/2", cfg.Storage.MaxConns, cfg.Storage.MinConns)
	}
	if cfg.Storage.MaxConnLifetime != 30*time.Minute {
		t.Fatalf("MaxConnLifetime = %v, want 30m", cfg.Storage.MaxConnLifetime)
	}
	if cfg.Storage.MaxConnIdleTime != 5*time.Minute {
		t.Fatalf("MaxConnIdleTime = %v, want 5m", cfg.Storage.MaxConnIdleTime)
	}
	if cfg.Storage.HealthCheckPeriod != 30*time.Second {
		t.Fatalf("HealthCheckPeriod = %v, want 30s", cfg.Storage.HealthCheckPeriod)
	}
	if cfg.Storage.ConnectTimeout != 5*time.Second {
		t.Fatalf("ConnectTimeout = %v, want 5s", cfg.Storage.ConnectTimeout)
	}
	if len(cfg.Catalog.Models) != 0 {
		t.Fatalf("Models = %v, want empty", cfg.Catalog.Models)
	}
	if cfg.Log.Level != "info" || cfg.Log.Format != "json" {
		t.Fatalf("Log = %+v, want info/json", cfg.Log)
	}
}

func TestLoadRepoDefaultConfigYAML(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("REGISTRY_STORAGE_DRIVER", DriverMemory)

	cfg, err := Load(filepath.Join("..", "..", "configs", "config.example.yaml"))
	if err != nil {
		t.Fatalf("Load configs/config.example.yaml failed: %v", err)
	}
	def := Default()
	def.Storage.Driver = DriverMemory
	if cfg.Server != def.Server || cfg.Storage != def.Storage || cfg.Log != def.Log || !slices.Equal(cfg.Catalog.Models, def.Catalog.Models) {
		t.Fatalf("loaded config mismatch:\ngot:  %+v\nwant: %+v", cfg, def)
	}
}

func TestLoadYAMLAndEnvOverrides(t *testing.T) {
	clearConfigEnv(t)

	yamlContent := `
server:
  unix_socket: "/tmp/custom.sock"
  max_recv_msg_bytes: 262144
  rpc_timeout: "10s"
  stop_timeout: "7s"
  http:
    enabled: false
    addr: "127.0.0.1:8181"
  grpc:
    enabled: false
    addr: "127.0.0.1:9191"
storage:
  driver: "postgres"
  max_conns: 24
  min_conns: 4
  max_conn_lifetime: "1h"
  max_conn_idle_time: "10m"
  health_check_period: "1m"
  connect_timeout: "3s"
catalog:
  models:
    - " model-b "
    - "model-a"
    - "model-b"
    - ""
log:
  level: "debug"
  format: "text"
`
	path := writeTempYAML(t, yamlContent)
	t.Setenv("DATABASE_URL", "postgres://user:supersecret@localhost:5432/registry")
	t.Setenv("AGENT_REGISTRY_SOCKET", "/tmp/env.sock")
	t.Setenv("REGISTRY_READ_TOKEN", "test-read-token-0123456789abcdef")
	t.Setenv("REGISTRY_HTTP_ADDR", "127.0.0.1:8888")
	t.Setenv("REGISTRY_GRPC_ADDR", "127.0.0.1:9999")
	t.Setenv("REGISTRY_LOG_LEVEL", "WARN")
	t.Setenv("REGISTRY_LOG_FORMAT", "JSON")
	t.Setenv("AGENT_MODELS", " gpt-4o , claude-3.7 , gpt-4o , ")

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	if cfg.Server.UnixSocket != "/tmp/env.sock" {
		t.Fatalf("UnixSocket = %q, want /tmp/env.sock", cfg.Server.UnixSocket)
	}
	if cfg.Server.MaxRecvMsgBytes != 262144 {
		t.Fatalf("MaxRecvMsgBytes = %d, want 262144", cfg.Server.MaxRecvMsgBytes)
	}
	if cfg.Server.RPCTimeout != 10*time.Second || cfg.Server.StopTimeout != 7*time.Second {
		t.Fatalf("timeouts = %v/%v, want 10s/7s", cfg.Server.RPCTimeout, cfg.Server.StopTimeout)
	}
	if !cfg.Server.HTTP.Enabled || cfg.Server.HTTP.Addr != "127.0.0.1:8888" {
		t.Fatalf("HTTP = %+v, want enabled 127.0.0.1:8888", cfg.Server.HTTP)
	}
	if !cfg.Server.GRPC.Enabled || cfg.Server.GRPC.Addr != "127.0.0.1:9999" {
		t.Fatalf("GRPC = %+v, want enabled 127.0.0.1:9999", cfg.Server.GRPC)
	}
	if cfg.Storage.MaxConns != 24 || cfg.Storage.MinConns != 4 {
		t.Fatalf("pool conns = %d/%d, want 24/4", cfg.Storage.MaxConns, cfg.Storage.MinConns)
	}
	if cfg.Storage.MaxConnLifetime != time.Hour || cfg.Storage.MaxConnIdleTime != 10*time.Minute {
		t.Fatalf("lifetimes = %v/%v", cfg.Storage.MaxConnLifetime, cfg.Storage.MaxConnIdleTime)
	}
	if cfg.Storage.HealthCheckPeriod != time.Minute || cfg.Storage.ConnectTimeout != 3*time.Second {
		t.Fatalf("health/connect = %v/%v", cfg.Storage.HealthCheckPeriod, cfg.Storage.ConnectTimeout)
	}
	wantModels := []string{"claude-3.7", "gpt-4o"}
	if !slices.Equal(cfg.Catalog.Models, wantModels) {
		t.Fatalf("Models = %v, want %v", cfg.Catalog.Models, wantModels)
	}
	if cfg.Log.Level != "warn" || cfg.Log.Format != "json" {
		t.Fatalf("Log = %+v, want warn/json", cfg.Log)
	}
}

func TestLoadFromAgentRegistryConfigEnvAndEmptyModels(t *testing.T) {
	clearConfigEnv(t)

	path := writeTempYAML(t, "storage:\n  driver: memory\ncatalog:\n  models: [\"m1\", \"m2\"]\n")
	t.Setenv("AGENT_REGISTRY_CONFIG", path)
	t.Setenv("AGENT_MODELS", "")

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if len(cfg.Catalog.Models) != 0 {
		t.Fatalf("Models = %v, want empty when AGENT_MODELS explicitly empty", cfg.Catalog.Models)
	}
}

func TestLoadRejectsUnknownYAMLField(t *testing.T) {
	clearConfigEnv(t)

	path := writeTempYAML(t, "storage:\n  driver: memory\n  max_conections: 10\n")
	_, err := Load(path)
	if err == nil {
		t.Fatal("expected error for unknown YAML field, got nil")
	}
	if !strings.Contains(err.Error(), "max_conections") {
		t.Fatalf("error = %q, expected field name max_conections", err.Error())
	}
}

func TestLoadEmptyYAMLUsesDefaults(t *testing.T) {
	clearConfigEnv(t)

	path := writeTempYAML(t, "")
	t.Setenv("REGISTRY_STORAGE_DRIVER", DriverMemory)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load empty YAML failed: %v", err)
	}
	if cfg.Server.MaxRecvMsgBytes != 131072 {
		t.Fatalf("MaxRecvMsgBytes = %d, want default 131072", cfg.Server.MaxRecvMsgBytes)
	}
}

func TestValidateRejectsInvalidConfigsWithoutLeakingDSN(t *testing.T) {
	secretDSN := "postgres://admin:TopSecretP@ssw0rd!@db.internal:5432/registry"

	tests := []struct {
		name   string
		mutate func(*Config)
	}{
		{
			name: "empty unix socket",
			mutate: func(c *Config) {
				c.Storage.Driver = DriverMemory
				c.Server.UnixSocket = "  "
			},
		},
		{
			name: "recv msg too small",
			mutate: func(c *Config) {
				c.Storage.Driver = DriverMemory
				c.Server.MaxRecvMsgBytes = 512
			},
		},
		{
			name: "recv msg too large",
			mutate: func(c *Config) {
				c.Storage.Driver = DriverMemory
				c.Server.MaxRecvMsgBytes = (16 << 20) + 1
			},
		},
		{
			name: "zero rpc timeout",
			mutate: func(c *Config) {
				c.Storage.Driver = DriverMemory
				c.Server.RPCTimeout = 0
			},
		},
		{
			name: "negative stop timeout",
			mutate: func(c *Config) {
				c.Storage.Driver = DriverMemory
				c.Server.StopTimeout = -time.Second
			},
		},
		{
			name: "http enabled with empty addr",
			mutate: func(c *Config) {
				c.Storage.Driver = DriverMemory
				c.Server.HTTP = TransportConfig{Enabled: true, Addr: ""}
			},
		},
		{
			name: "grpc enabled with invalid addr",
			mutate: func(c *Config) {
				c.Storage.Driver = DriverMemory
				c.Server.GRPC = TransportConfig{Enabled: true, Addr: "no-port"}
			},
		},
		{
			name: "invalid storage driver",
			mutate: func(c *Config) {
				c.Storage.Driver = "sqlite"
				c.Storage.DatabaseURL = secretDSN
			},
		},
		{
			name: "postgres missing database url",
			mutate: func(c *Config) {
				c.Storage.Driver = DriverPostgres
				c.Storage.DatabaseURL = ""
			},
		},
		{
			name: "max conns zero",
			mutate: func(c *Config) {
				c.Storage.Driver = DriverPostgres
				c.Storage.DatabaseURL = secretDSN
				c.Storage.MaxConns = 0
			},
		},
		{
			name: "min conns negative",
			mutate: func(c *Config) {
				c.Storage.Driver = DriverMemory
				c.Storage.MinConns = -1
			},
		},
		{
			name: "min conns exceeds max conns",
			mutate: func(c *Config) {
				c.Storage.Driver = DriverPostgres
				c.Storage.DatabaseURL = secretDSN
				c.Storage.MaxConns = 4
				c.Storage.MinConns = 5
			},
		},
		{
			name: "zero max conn lifetime",
			mutate: func(c *Config) {
				c.Storage.Driver = DriverMemory
				c.Storage.MaxConnLifetime = 0
			},
		},
		{
			name: "zero max conn idle time",
			mutate: func(c *Config) {
				c.Storage.Driver = DriverMemory
				c.Storage.MaxConnIdleTime = 0
			},
		},
		{
			name: "zero health check period",
			mutate: func(c *Config) {
				c.Storage.Driver = DriverMemory
				c.Storage.HealthCheckPeriod = 0
			},
		},
		{
			name: "zero connect timeout",
			mutate: func(c *Config) {
				c.Storage.Driver = DriverMemory
				c.Storage.ConnectTimeout = 0
			},
		},
		{
			name: "invalid log level",
			mutate: func(c *Config) {
				c.Storage.Driver = DriverMemory
				c.Log.Level = "verbose"
			},
		},
		{
			name: "invalid log format",
			mutate: func(c *Config) {
				c.Storage.Driver = DriverMemory
				c.Log.Format = "yaml"
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Default()
			tc.mutate(&cfg)
			err := cfg.Validate()
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			if strings.Contains(err.Error(), "TopSecret") || strings.Contains(err.Error(), secretDSN) {
				t.Fatalf("validation error leaked secret DSN: %v", err)
			}
		})
	}
}

func TestParseModelList(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want []string
	}{
		{name: "empty", raw: "", want: nil},
		{name: "whitespace and commas", raw: " ,  , ", want: nil},
		{name: "single", raw: " gpt-4.1 ", want: []string{"gpt-4.1"}},
		{name: "sort and dedupe", raw: "z, a, m, a,  z , ", want: []string{"a", "m", "z"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseModelList(tc.raw)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("ParseModelList(%q) = %v, want %v", tc.raw, got, tc.want)
			}
		})
	}
}

func clearConfigEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"AGENT_REGISTRY_CONFIG",
		"DATABASE_URL",
		"REGISTRY_STORAGE_DRIVER",
		"AGENT_REGISTRY_SOCKET",
		"AGENT_MODELS",
		"REGISTRY_ALLOW_UNRESTRICTED_MODELS",
		"REGISTRY_READ_TOKEN",
		"REGISTRY_ADMIN_TOKEN",
		"REGISTRY_TLS_CERT_FILE",
		"REGISTRY_TLS_KEY_FILE",
		"REGISTRY_HTTP_ADDR",
		"REGISTRY_GRPC_ADDR",
		"REGISTRY_LOG_LEVEL",
		"REGISTRY_LOG_FORMAT",
	} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
}

func writeTempYAML(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatalf("write temp config: %v", err)
	}
	return path
}

func TestPrivateConfigOverride(t *testing.T) {
	clearConfigEnv(t)
	t.Chdir(t.TempDir())
	t.Setenv("REGISTRY_STORAGE_DRIVER", DriverMemory)
	if _, err := Load(""); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir("configs", 0700); err != nil {
		t.Fatal(err)
	}
	data := []byte("catalog:\n  models: [local-model]\n")
	if err := os.WriteFile("configs/config.yaml", data, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load("")
	if err != nil || !slices.Equal(cfg.Catalog.Models, []string{"local-model"}) {
		t.Fatal("local model allowlist was not loaded", err)
	}
	t.Setenv("AGENT_REGISTRY_CONFIG", "missing.yaml")
	if _, err := Load(""); err == nil {
		t.Fatal("missing explicit file should fail")
	}
}
