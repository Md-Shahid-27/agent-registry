package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/Md-Shahid-27/agent-registry/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return fmt.Errorf("set DATABASE_URL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("cannot connect to registry database: timed out")
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			return fmt.Errorf("cannot connect to registry database: sqlstate %s", pgErr.Code)
		}
		return fmt.Errorf("cannot connect to registry database")
	}
	defer func() { _ = conn.Close(context.Background()) }()
	return migrations.Apply(ctx, conn)
}
