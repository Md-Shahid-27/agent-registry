package integration_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	"github.com/Md-Shahid-27/agent-registry/internal/bootstrap"
	"github.com/Md-Shahid-27/agent-registry/internal/config"
	"github.com/Md-Shahid-27/agent-registry/internal/data/persistence"
	"github.com/Md-Shahid-27/agent-registry/internal/data/repository"
	api "github.com/Md-Shahid-27/agent-registry/registry_api"
)

func withSearchPath(baseURL, schema string) (string, error) {
	u, err := url.Parse(baseURL)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func randomSchema(t *testing.T) string {
	t.Helper()
	var buf [12]byte
	if _, err := rand.Read(buf[:]); err != nil {
		t.Fatalf("generate random schema suffix: %v", err)
	}
	return "test_" + hex.EncodeToString(buf[:])
}

func TestPostgresEndToEnd(t *testing.T) {
	baseURL := os.Getenv("TEST_DATABASE_URL")
	if baseURL == "" {
		t.Skip("Set TEST_DATABASE_URL to run live PostgreSQL integration tests")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	adminPool, err := pgxpool.New(ctx, baseURL)
	if err != nil {
		t.Fatalf("connect admin pool: %v", err)
	}
	t.Cleanup(adminPool.Close)

	schema := randomSchema(t)
	if _, err := adminPool.Exec(ctx, fmt.Sprintf("CREATE SCHEMA %s", schema)); err != nil {
		t.Fatalf("create schema %s: %v", schema, err)
	}
	t.Cleanup(func() {
		dropCtx, dropCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer dropCancel()
		_, _ = adminPool.Exec(dropCtx, fmt.Sprintf("DROP SCHEMA IF EXISTS %s CASCADE", schema))
	})

	root := repoRoot(t)
	for _, mig := range []string{"001_registry.sql", "002_registry_hardening.sql"} {
		sqlBytes, err := os.ReadFile(filepath.Join(root, "migrations", mig))
		if err != nil {
			t.Fatalf("read migration %s: %v", mig, err)
		}
		stmt := fmt.Sprintf("SET search_path = %s;\n%s", schema, string(sqlBytes))
		if _, err := adminPool.Exec(ctx, stmt); err != nil {
			t.Fatalf("apply migration %s: %v", mig, err)
		}
	}

	schemaURL, err := withSearchPath(baseURL, schema)
	if err != nil {
		t.Fatalf("build schema DSN: %v", err)
	}

	// Verify direct persistence.OpenPool + repository.NewPostgresRepository wiring.
	pool, err := persistence.OpenPool(ctx, schemaURL, persistence.DefaultPoolOptions())
	if err != nil {
		t.Fatalf("persistence.OpenPool: %v", err)
	}
	repo := repository.NewPostgresRepository(pool)
	if repo == nil {
		pool.Close()
		t.Fatal("expected non-nil PostgresRepository")
	}
	pool.Close()

	// Exercise full Kratos app lifecycle backed by PostgreSQL.
	launch := func() (api.AgentRegistryClient, func()) {
		t.Helper()
		cfg := config.Default()
		cfg.Storage.Driver = config.DriverPostgres
		cfg.Storage.DatabaseURL = schemaURL
		cfg.Server.UnixSocket = filepath.Join(t.TempDir(), "sock", "pg-registry.sock")
		cfg.Catalog.Models = []string{"example", "other"}
		cfg.Log.Level = "error"

		app, err := bootstrap.Build(ctx, cfg, "pg-test")
		if err != nil {
			t.Fatalf("bootstrap.Build(postgres): %v", err)
		}
		runErr := make(chan error, 1)
		go func() {
			runErr <- app.Kratos.Run()
		}()

		conn, err := grpc.NewClient(
			"unix://"+cfg.Server.UnixSocket,
			grpc.WithTransportCredentials(insecure.NewCredentials()),
		)
		if err != nil {
			_ = app.Kratos.Stop()
			app.Close()
			t.Fatalf("grpc.NewClient: %v", err)
		}
		client := api.NewAgentRegistryClient(conn)

		stop := func() {
			_ = conn.Close()
			_ = app.Kratos.Stop()
			<-runErr
			app.Close()
		}

		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			pctx, pcancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			_, err = client.ListModels(pctx, &api.ModelQuery{})
			pcancel()
			if err == nil {
				return client, stop
			}
			time.Sleep(20 * time.Millisecond)
		}
		stop()
		t.Fatalf("postgres-backed server did not become ready: %v", err)
		return nil, nil
	}

	client, stop := launch()
	first, err := client.CreateAgent(ctx, &api.CreateRequest{
		AgentId: "ops",
		Config:  &api.Configuration{Model: "example", SystemPrompt: "PG check"},
	})
	if err != nil {
		stop()
		t.Fatalf("CreateAgent: %v", err)
	}
	if _, err := client.PublishAgent(ctx, &api.VersionRequest{AgentId: "ops", Version: 1}); err != nil {
		stop()
		t.Fatalf("PublishAgent(1): %v", err)
	}
	if _, err := client.SelectConfig(ctx, &api.Selection{System: "billing", AgentId: "ops", Version: 1}); err != nil {
		stop()
		t.Fatalf("SelectConfig: %v", err)
	}

	// Concurrent edits: exactly 1 OK, 7 ABORTED.
	const workers = 8
	codesCh := make(chan codes.Code, workers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			<-start
			_, err := client.DraftAgent(ctx, &api.DraftRequest{
				AgentId:         "ops",
				ExpectedVersion: 1,
				Config:          &api.Configuration{Model: "other", SystemPrompt: fmt.Sprintf("draft-%d", id)},
			})
			codesCh <- status.Code(err)
		}(i)
	}
	close(start)
	wg.Wait()
	close(codesCh)

	counts := make(map[codes.Code]int)
	for c := range codesCh {
		counts[c]++
	}
	if counts[codes.OK] != 1 || counts[codes.Aborted] != workers-1 {
		stop()
		t.Fatalf("expected 1 OK and %d ABORTED, got %v", workers-1, counts)
	}

	// Rollback on invalid publish: must fail with ABORTED and leave history/published untouched.
	if _, err := client.PublishAgent(ctx, &api.VersionRequest{AgentId: "ops", Version: 99}); status.Code(err) != codes.Aborted {
		stop()
		t.Fatalf("expected ABORTED for invalid publish, got %v", err)
	}
	hist, err := client.ListVersions(ctx, &api.HistoryRequest{AgentId: "ops"})
	if err != nil {
		stop()
		t.Fatalf("ListVersions: %v", err)
	}
	versions := make([]uint32, 0, len(hist.Agents))
	for _, r := range hist.Agents {
		versions = append(versions, r.Version)
	}
	if !slices.Equal(versions, []uint32{2, 1}) {
		stop()
		t.Fatalf("expected versions [2 1], got %v", versions)
	}
	stop()

	// Restart against the same schema and verify persistence.
	client2, stop2 := launch()
	defer stop2()

	active, err := client2.ResolveAgent(ctx, &api.ResolveRequest{
		Selector: &api.ResolveRequest_System{System: "billing"},
	})
	if err != nil {
		t.Fatalf("ResolveAgent after restart: %v", err)
	}
	if active.Version != first.Version || active.Config.SystemPrompt != first.Config.SystemPrompt {
		t.Fatalf("persisted selection mismatch: got %v, want version=%d prompt=%q", active, first.Version, first.Config.SystemPrompt)
	}
}
