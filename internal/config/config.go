// Package config defines typed runtime configuration, YAML loading,
// environment overrides, and validation for the agent registry.
package config

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	DriverPostgres = "postgres"
	DriverMemory   = "memory"

	MinRecvMsgBytes = 1024
	MaxRecvMsgBytes = 16 << 20 // 16 MiB
)

// Config is the root configuration structure for the agent registry.
type Config struct {
	Server  ServerConfig  `yaml:"server"`
	Storage StorageConfig `yaml:"storage"`
	Catalog CatalogConfig `yaml:"catalog"`
	Log     LogConfig     `yaml:"log"`
}

// ServerConfig configures transports, message limits, and lifecycle timeouts.
type ServerConfig struct {
	UnixSocket      string          `yaml:"unix_socket"`
	MaxRecvMsgBytes int             `yaml:"max_recv_msg_bytes"`
	RPCTimeout      time.Duration   `yaml:"rpc_timeout"`
	StopTimeout     time.Duration   `yaml:"stop_timeout"`
	HTTP            TransportConfig `yaml:"http"`
	GRPC            TransportConfig `yaml:"grpc"`
	TLSCertFile     string          `yaml:"tls_cert_file"`
	TLSKeyFile      string          `yaml:"tls_key_file"`
	Tokens          Tokens          `yaml:"-" json:"-"`
}

// TransportConfig configures an optional TCP listener.
type TransportConfig struct {
	Enabled bool   `yaml:"enabled"`
	Addr    string `yaml:"addr"`
}

// StorageConfig configures the backing repository and PostgreSQL pool.
type StorageConfig struct {
	Driver            string        `yaml:"driver"`
	DatabaseURL       string        `yaml:"database_url" json:"-"`
	MaxConns          int32         `yaml:"max_conns"`
	MinConns          int32         `yaml:"min_conns"`
	MaxConnLifetime   time.Duration `yaml:"max_conn_lifetime"`
	MaxConnIdleTime   time.Duration `yaml:"max_conn_idle_time"`
	HealthCheckPeriod time.Duration `yaml:"health_check_period"`
	ConnectTimeout    time.Duration `yaml:"connect_timeout"`
}

// String redacts DatabaseURL so formatting StorageConfig never leaks credentials.
func (s StorageConfig) String() string {
	return fmt.Sprintf("StorageConfig{Driver:%q, DatabaseURL:[redacted], MaxConns:%d, MinConns:%d}", s.Driver, s.MaxConns, s.MinConns)
}

// GoString redacts DatabaseURL for %#v formatting.
func (s StorageConfig) GoString() string {
	return s.String()
}

// CatalogConfig configures the allowed model catalog.
type CatalogConfig struct {
	AllowUnrestricted bool     `yaml:"allow_unrestricted"`
	Models            []string `yaml:"models"`
}

// LogConfig configures structured logging.
type LogConfig struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
}

// Default returns safe default configuration values matching configs/config.example.yaml.
func Default() Config {
	return Config{
		Server: ServerConfig{
			UnixSocket:      "run/agent-registry.sock",
			MaxRecvMsgBytes: 131072, // 128 KiB
			RPCTimeout:      5 * time.Second,
			StopTimeout:     5 * time.Second,
			HTTP: TransportConfig{
				Enabled: false,
				Addr:    "127.0.0.1:8080",
			},
			GRPC: TransportConfig{
				Enabled: false,
				Addr:    "127.0.0.1:9090",
			},
		},
		Storage: StorageConfig{
			Driver:            DriverPostgres,
			DatabaseURL:       "",
			MaxConns:          16,
			MinConns:          2,
			MaxConnLifetime:   30 * time.Minute,
			MaxConnIdleTime:   5 * time.Minute,
			HealthCheckPeriod: 30 * time.Second,
			ConnectTimeout:    5 * time.Second,
		},
		Catalog: CatalogConfig{
			Models: nil,
		},
		Log: LogConfig{
			Level:  "info",
			Format: "json",
		},
	}
}

// Load builds configuration from Default(), an optional YAML file (path or
// AGENT_REGISTRY_CONFIG), and environment variable overrides, then validates it.
func Load(path string) (Config, error) {
	cfg := Default()

	if path == "" {
		path = os.Getenv("AGENT_REGISTRY_CONFIG")
	}
	// A missing local override is normal on a fresh checkout.
	// An explicit configuration path must always be readable.
	if path == "" {
		const local = "configs/config.yaml"
		if _, err := os.Stat(local); !errors.Is(err, os.ErrNotExist) {
			path = local
		}
	}
	if path != "" {
		if err := decodeYAMLFile(path, &cfg); err != nil {
			return Config{}, err
		}
	}

	cfg.Catalog.Models = normalizeModels(cfg.Catalog.Models)
	applyEnvOverrides(&cfg)
	if raw, ok := os.LookupEnv("REGISTRY_ALLOW_UNRESTRICTED_MODELS"); ok {
		switch raw {
		case "true":
			cfg.Catalog.AllowUnrestricted = true
		case "false":
			cfg.Catalog.AllowUnrestricted = false
		default:
			return Config{}, errors.New("REGISTRY_ALLOW_UNRESTRICTED_MODELS must be true or false")
		}
	}
	cfg.Storage.Driver = strings.ToLower(strings.TrimSpace(cfg.Storage.Driver))
	cfg.Log.Level = strings.ToLower(strings.TrimSpace(cfg.Log.Level))
	cfg.Log.Format = strings.ToLower(strings.TrimSpace(cfg.Log.Format))

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func decodeYAMLFile(path string, dst *Config) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("config: open %q: %w", path, err)
	}
	defer func() { _ = f.Close() }()

	dec := yaml.NewDecoder(f)
	dec.KnownFields(true)
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return fmt.Errorf("config: decode %q: %w", path, err)
	}
	return nil
}

func applyEnvOverrides(cfg *Config) {
	if v := os.Getenv("DATABASE_URL"); v != "" {
		cfg.Storage.DatabaseURL = v
	}
	if v := os.Getenv("REGISTRY_STORAGE_DRIVER"); v != "" {
		cfg.Storage.Driver = v
	}
	if v := os.Getenv("AGENT_REGISTRY_SOCKET"); v != "" {
		cfg.Server.UnixSocket = v
	}
	if raw, ok := os.LookupEnv("AGENT_MODELS"); ok {
		cfg.Catalog.Models = ParseModelList(raw)
	}
	cfg.Server.Tokens = Tokens{Read: os.Getenv("REGISTRY_READ_TOKEN"), Admin: os.Getenv("REGISTRY_ADMIN_TOKEN")}
	if v := os.Getenv("REGISTRY_TLS_CERT_FILE"); v != "" {
		cfg.Server.TLSCertFile = v
	}
	if v := os.Getenv("REGISTRY_TLS_KEY_FILE"); v != "" {
		cfg.Server.TLSKeyFile = v
	}
	if v := os.Getenv("REGISTRY_HTTP_ADDR"); v != "" {
		cfg.Server.HTTP.Addr = v
		cfg.Server.HTTP.Enabled = true
	}
	if v := os.Getenv("REGISTRY_GRPC_ADDR"); v != "" {
		cfg.Server.GRPC.Addr = v
		cfg.Server.GRPC.Enabled = true
	}
	if v := os.Getenv("REGISTRY_LOG_LEVEL"); v != "" {
		cfg.Log.Level = v
	}
	if v := os.Getenv("REGISTRY_LOG_FORMAT"); v != "" {
		cfg.Log.Format = v
	}
}

// Validate checks configuration invariants without exposing secret values.
func (c Config) Validate() error {
	if strings.TrimSpace(c.Server.UnixSocket) == "" {
		return errors.New("config: server.unix_socket must not be empty")
	}
	if c.Server.MaxRecvMsgBytes < MinRecvMsgBytes || c.Server.MaxRecvMsgBytes > MaxRecvMsgBytes {
		return fmt.Errorf("config: server.max_recv_msg_bytes must be between %d and %d", MinRecvMsgBytes, MaxRecvMsgBytes)
	}
	if c.Server.RPCTimeout <= 0 {
		return errors.New("config: server.rpc_timeout must be positive")
	}
	if c.Server.StopTimeout <= 0 {
		return errors.New("config: server.stop_timeout must be positive")
	}
	if c.Server.HTTP.Enabled {
		if err := validateAddr("server.http.addr", c.Server.HTTP.Addr); err != nil {
			return err
		}
	}
	if c.Server.GRPC.Enabled {
		if err := validateAddr("server.grpc.addr", c.Server.GRPC.Addr); err != nil {
			return err
		}
	}

	if err := c.Server.validateNetwork(); err != nil {
		return err
	}

	switch c.Storage.Driver {
	case DriverPostgres:
		if strings.TrimSpace(c.Storage.DatabaseURL) == "" {
			return errors.New("config: storage.database_url is required when storage.driver is \"postgres\"")
		}
	case DriverMemory:
	default:
		return fmt.Errorf("config: storage.driver must be %q or %q, got %q", DriverPostgres, DriverMemory, c.Storage.Driver)
	}

	if c.Storage.MaxConns <= 0 {
		return errors.New("config: storage.max_conns must be positive")
	}
	if c.Storage.MinConns < 0 {
		return errors.New("config: storage.min_conns must not be negative")
	}
	if c.Storage.MinConns > c.Storage.MaxConns {
		return errors.New("config: storage.min_conns must not exceed storage.max_conns")
	}
	if c.Storage.MaxConnLifetime <= 0 {
		return errors.New("config: storage.max_conn_lifetime must be positive")
	}
	if c.Storage.MaxConnIdleTime <= 0 {
		return errors.New("config: storage.max_conn_idle_time must be positive")
	}
	if c.Storage.HealthCheckPeriod <= 0 {
		return errors.New("config: storage.health_check_period must be positive")
	}
	if c.Storage.ConnectTimeout <= 0 {
		return errors.New("config: storage.connect_timeout must be positive")
	}

	switch c.Log.Level {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("config: log.level must be one of debug, info, warn, error; got %q", c.Log.Level)
	}
	switch c.Log.Format {
	case "json", "text":
	default:
		return fmt.Errorf("config: log.format must be json or text; got %q", c.Log.Format)
	}

	return nil
}

func validateAddr(field, addr string) error {
	trimmed := strings.TrimSpace(addr)
	if trimmed == "" {
		return fmt.Errorf("config: %s must not be empty when enabled", field)
	}
	if _, _, err := net.SplitHostPort(trimmed); err != nil {
		return fmt.Errorf("config: %s must be a valid host:port address: %w", field, err)
	}
	return nil
}

// ParseModelList splits a comma-separated list of model IDs, trims whitespace,
// drops empty entries, sorts lexicographically, and deduplicates.
func ParseModelList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	return normalizeModels(strings.Split(raw, ","))
}

func normalizeModels(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		trimmed := strings.TrimSpace(item)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		return nil
	}
	slices.Sort(out)
	return slices.Compact(out)
}
