package persistence

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestBuildPoolConfigAppliesOptions(t *testing.T) {
	opts := PoolOptions{
		MaxConns:          20,
		MinConns:          4,
		MaxConnLifetime:   45 * time.Minute,
		MaxConnIdleTime:   8 * time.Minute,
		HealthCheckPeriod: 15 * time.Second,
		ConnectTimeout:    3 * time.Second,
	}

	cfg, err := buildPoolConfig("postgres://user:pass@localhost:5432/registry?sslmode=disable", opts)
	if err != nil {
		t.Fatalf("buildPoolConfig failed: %v", err)
	}
	if cfg.MaxConns != 20 || cfg.MinConns != 4 {
		t.Fatalf("MaxConns/MinConns = %d/%d, want 20/4", cfg.MaxConns, cfg.MinConns)
	}
	if cfg.MaxConnLifetime != 45*time.Minute {
		t.Fatalf("MaxConnLifetime = %v, want 45m", cfg.MaxConnLifetime)
	}
	if cfg.MaxConnIdleTime != 8*time.Minute {
		t.Fatalf("MaxConnIdleTime = %v, want 8m", cfg.MaxConnIdleTime)
	}
	if cfg.HealthCheckPeriod != 15*time.Second {
		t.Fatalf("HealthCheckPeriod = %v, want 15s", cfg.HealthCheckPeriod)
	}
	if cfg.ConnConfig.ConnectTimeout != 3*time.Second {
		t.Fatalf("ConnectTimeout = %v, want 3s", cfg.ConnConfig.ConnectTimeout)
	}
}

func TestBuildPoolConfigSanitizesErrors(t *testing.T) {
	badURL := "postgres://admin:UltraSecretPass123@:badport/registry"
	_, err := buildPoolConfig(badURL, DefaultPoolOptions())
	if err == nil {
		t.Fatal("expected error for invalid DSN, got nil")
	}
	if strings.Contains(err.Error(), "UltraSecret") || strings.Contains(err.Error(), badURL) {
		t.Fatalf("error leaked secret DSN: %v", err)
	}

	_, err = buildPoolConfig("   ", DefaultPoolOptions())
	if err == nil {
		t.Fatal("expected error for empty DSN, got nil")
	}
}

func TestBuildPoolConfigValidatesPoolOptions(t *testing.T) {
	dsn := "postgres://user:pass@localhost:5432/registry"
	tests := []struct {
		name string
		opts PoolOptions
	}{
		{name: "negative max conns", opts: PoolOptions{MaxConns: -1}},
		{name: "negative min conns", opts: PoolOptions{MinConns: -1}},
		{name: "min exceeds max", opts: PoolOptions{MaxConns: 2, MinConns: 3}},
		{name: "negative lifetime", opts: PoolOptions{MaxConnLifetime: -time.Second}},
		{name: "negative idle time", opts: PoolOptions{MaxConnIdleTime: -time.Second}},
		{name: "negative health check", opts: PoolOptions{HealthCheckPeriod: -time.Second}},
		{name: "negative connect timeout", opts: PoolOptions{ConnectTimeout: -time.Second}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := buildPoolConfig(dsn, tc.opts); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestSanitizeError(t *testing.T) {
	if err := sanitizeError("ping", context.DeadlineExceeded); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded wrapping, got %v", err)
	}
	if err := sanitizeError("ping", context.Canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected Canceled wrapping, got %v", err)
	}
	pgErr := &pgconn.PgError{Code: "42P01", Detail: "secret detail"}
	got := sanitizeError("verify schema", pgErr)
	if !strings.Contains(got.Error(), "42P01") || strings.Contains(got.Error(), "secret detail") {
		t.Fatalf("unexpected sanitized PgError: %v", got)
	}
	generic := sanitizeError("open pool", errors.New("dial postgres://user:secret@host:5432"))
	if strings.Contains(generic.Error(), "secret") {
		t.Fatalf("generic error leaked secret: %v", generic)
	}
}
