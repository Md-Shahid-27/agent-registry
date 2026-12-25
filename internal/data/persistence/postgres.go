// Package persistence owns PostgreSQL connection pooling and SQL queries
// matching sql/registry.sql. It must not import internal/domain.
package persistence

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultConnectTimeout = 5 * time.Second
	verifySchemaSQL       = `SELECT agent_heads.archived FROM agent_heads, revisions, selections, registry_audit LIMIT 0`
)

// PoolOptions configures pgxpool sizing, lifecycle, and connection timeouts.
type PoolOptions struct {
	MaxConns          int32
	MinConns          int32
	MaxConnLifetime   time.Duration
	MaxConnIdleTime   time.Duration
	HealthCheckPeriod time.Duration
	ConnectTimeout    time.Duration
}

// DefaultPoolOptions returns conservative defaults matching config.Default().
func DefaultPoolOptions() PoolOptions {
	return PoolOptions{
		MaxConns:          16,
		MinConns:          2,
		MaxConnLifetime:   30 * time.Minute,
		MaxConnIdleTime:   5 * time.Minute,
		HealthCheckPeriod: 30 * time.Second,
		ConnectTimeout:    defaultConnectTimeout,
	}
}

// OpenPool parses databaseURL, applies pool options, connects, pings with a
// bounded timeout, and verifies required schema tables exist.
// Returned errors are sanitized so DSNs and credentials are never exposed.
func OpenPool(ctx context.Context, databaseURL string, opts PoolOptions) (*pgxpool.Pool, error) {
	cfg, err := buildPoolConfig(databaseURL, opts)
	if err != nil {
		return nil, err
	}

	timeout := opts.ConnectTimeout
	if timeout <= 0 {
		timeout = defaultConnectTimeout
	}
	connectCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	pool, err := pgxpool.NewWithConfig(connectCtx, cfg)
	if err != nil {
		return nil, sanitizeError("open pool", err)
	}

	if err := pool.Ping(connectCtx); err != nil {
		pool.Close()
		return nil, sanitizeError("ping database", err)
	}

	if err := VerifySchema(connectCtx, pool); err != nil {
		pool.Close()
		return nil, err
	}

	return pool, nil
}

// VerifySchema checks that the required registry tables exist and are readable.
func VerifySchema(ctx context.Context, db DBTX) error {
	if _, err := db.Exec(ctx, verifySchemaSQL); err != nil {
		return sanitizeError("verify schema (agent_heads, revisions, selections, registry_audit)", err)
	}
	return nil
}

func buildPoolConfig(databaseURL string, opts PoolOptions) (*pgxpool.Config, error) {
	if strings.TrimSpace(databaseURL) == "" {
		return nil, errors.New("persistence: database URL must not be empty")
	}
	if err := validatePoolOptions(opts); err != nil {
		return nil, err
	}

	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		// Never echo databaseURL or raw parse error text that may contain credentials.
		return nil, errors.New("persistence: invalid database URL")
	}

	if opts.MaxConns > 0 {
		cfg.MaxConns = opts.MaxConns
	}
	if opts.MinConns >= 0 && opts.MaxConns > 0 {
		cfg.MinConns = opts.MinConns
	} else if opts.MinConns > 0 {
		cfg.MinConns = opts.MinConns
	}
	if opts.MaxConnLifetime > 0 {
		cfg.MaxConnLifetime = opts.MaxConnLifetime
	}
	if opts.MaxConnIdleTime > 0 {
		cfg.MaxConnIdleTime = opts.MaxConnIdleTime
	}
	if opts.HealthCheckPeriod > 0 {
		cfg.HealthCheckPeriod = opts.HealthCheckPeriod
	}
	if opts.ConnectTimeout > 0 {
		cfg.ConnConfig.ConnectTimeout = opts.ConnectTimeout
	}

	return cfg, nil
}

func validatePoolOptions(opts PoolOptions) error {
	if opts.MaxConns < 0 {
		return errors.New("persistence: max_conns must not be negative")
	}
	if opts.MinConns < 0 {
		return errors.New("persistence: min_conns must not be negative")
	}
	if opts.MaxConns > 0 && opts.MinConns > opts.MaxConns {
		return errors.New("persistence: min_conns must not exceed max_conns")
	}
	if opts.MaxConnLifetime < 0 {
		return errors.New("persistence: max_conn_lifetime must not be negative")
	}
	if opts.MaxConnIdleTime < 0 {
		return errors.New("persistence: max_conn_idle_time must not be negative")
	}
	if opts.HealthCheckPeriod < 0 {
		return errors.New("persistence: health_check_period must not be negative")
	}
	if opts.ConnectTimeout < 0 {
		return errors.New("persistence: connect_timeout must not be negative")
	}
	return nil
}

func sanitizeError(op string, err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("persistence: %s: %w", op, context.DeadlineExceeded)
	}
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("persistence: %s: %w", op, context.Canceled)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return fmt.Errorf("persistence: %s: sqlstate %s", op, pgErr.Code)
	}
	return fmt.Errorf("persistence: %s failed", op)
}
