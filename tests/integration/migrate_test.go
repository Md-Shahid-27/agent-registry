package integration_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Md-Shahid-27/agent-registry/migrations"
	"github.com/jackc/pgx/v5"
)

func TestMigrationHistory(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set TEST_DATABASE_URL to run migration tests")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	exec := func(sql string) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	for _, scenario := range []string{"fresh", "legacy", "partial"} {
		t.Run(scenario, func(t *testing.T) {
			schema := randomSchema(t)
			exec("CREATE SCHEMA " + schema)
			defer exec("DROP SCHEMA " + schema + " CASCADE")
			exec("SET search_path = " + schema)
			if scenario == "partial" {
				exec("CREATE TABLE agent_heads(agent_id text)")
				if migrations.Apply(ctx, conn) == nil {
					t.Fatal("adopted incomplete schema")
				}
				return
			}
			if scenario == "legacy" {
				data, err := os.ReadFile(filepath.Join(repoRoot(t), "migrations", "001_registry.sql"))
				if err != nil {
					t.Fatal(err)
				}
				exec(string(data))
				exec("INSERT INTO agent_heads VALUES ('existing',1)")
			}
			for range 2 {
				if err := migrations.Apply(ctx, conn); err != nil {
					t.Fatal(err)
				}
			}
			var ok bool
			if err := conn.QueryRow(ctx, `SELECT count(*)>=3 AND to_regclass('registry_audit') IS NOT NULL AND to_regclass('selections_agent_version_idx') IS NOT NULL FROM registry_migrations`).Scan(&ok); err != nil || !ok {
				t.Fatalf("missing migrations: %v", err)
			}
			if scenario == "legacy" {
				if err := conn.QueryRow(ctx, "SELECT EXISTS(SELECT FROM agent_heads WHERE agent_id='existing')").Scan(&ok); err != nil || !ok {
					t.Fatalf("lost existing data: %v", err)
				}
			}
			exec("UPDATE registry_migrations SET checksum='changed'")
			if migrations.Apply(ctx, conn) == nil {
				t.Fatal("ignored checksum mismatch")
			}
		})
	}
}
