package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/Md-Shahid-27/agent-registry/migrations"
	"github.com/jackc/pgx/v5"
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
		return fmt.Errorf("cannot connect to registry database")
	}
	defer func() { _ = conn.Close(context.Background()) }()
	return migrations.Apply(ctx, conn)
}
