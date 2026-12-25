package contract_test

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/Md-Shahid-27/agent-registry/internal/bootstrap"
	"github.com/Md-Shahid-27/agent-registry/internal/config"
	api "github.com/Md-Shahid-27/agent-registry/registry_api"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("failed to resolve test file path")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

func startCompatServer(t *testing.T, models []string) api.AgentRegistryClient {
	t.Helper()

	cfg := config.Default()
	cfg.Storage.Driver = config.DriverMemory
	cfg.Server.UnixSocket = filepath.Join(t.TempDir(), "sock", "registry.sock")
	cfg.Server.HTTP.Enabled = false
	cfg.Server.GRPC.Enabled = false
	cfg.Catalog.Models = models
	cfg.Log.Level = "error"
	cfg.Log.Format = "json"

	app, err := bootstrap.Build(context.Background(), cfg, "contract-test")
	if err != nil {
		t.Fatalf("bootstrap.Build: %v", err)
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

	t.Cleanup(func() {
		_ = conn.Close()
		if err := app.Kratos.Stop(); err != nil {
			t.Errorf("app.Kratos.Stop: %v", err)
		}
		select {
		case err := <-runErr:
			if err != nil {
				t.Errorf("app.Kratos.Run exited with error: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("timed out waiting for app.Kratos.Run to stop")
		}
		app.Close()
	})

	deadline := time.Now().Add(5 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		_, lastErr = client.ListModels(ctx, &api.ModelQuery{})
		cancel()
		if lastErr == nil {
			return client
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("compat server did not become ready: %v", lastErr)
	return nil
}

func assertCode(t *testing.T, err error, want codes.Code) {
	t.Helper()
	if want == codes.OK {
		if err != nil {
			t.Fatalf("expected OK, got error: %v", err)
		}
		return
	}
	if err == nil {
		t.Fatalf("expected gRPC code %s, got nil", want)
	}
	if got := status.Code(err); got != want {
		t.Fatalf("expected gRPC code %s, got %s (%v)", want, got, err)
	}
}

func createOpsAgent(t *testing.T, client api.AgentRegistryClient) *api.Revision {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	rev, err := client.CreateAgent(ctx, &api.CreateRequest{
		AgentId: "ops",
		Config: &api.Configuration{
			Model:        "example",
			SystemPrompt: "Check health",
			Access: []*api.ToolAccess{
				{Server: "workspace", Tools: []string{"read_get_service_health"}},
			},
		},
	})
	if err != nil {
		t.Fatalf("CreateAgent(ops): %v", err)
	}
	return rev
}

func TestDraftsDoNotReplaceSelectedRevision(t *testing.T) {
	client := startCompatServer(t, []string{"example", "other"})
	ctx := context.Background()

	first := createOpsAgent(t, client)
	if first.Status != api.Revision_DRAFT {
		t.Fatalf("expected DRAFT, got %v", first.Status)
	}
	if first.Version != 1 {
		t.Fatalf("expected version 1, got %d", first.Version)
	}

	_, err := client.ResolveAgent(ctx, &api.ResolveRequest{
		Selector: &api.ResolveRequest_AgentId{AgentId: "ops"},
	})
	assertCode(t, err, codes.NotFound)

	sel := &api.Selection{System: "billing", AgentId: "ops", Version: 1}
	_, err = client.SelectConfig(ctx, sel)
	assertCode(t, err, codes.NotFound)

	if _, err := client.PublishAgent(ctx, &api.VersionRequest{AgentId: "ops", Version: 1}); err != nil {
		t.Fatalf("PublishAgent(1): %v", err)
	}
	if _, err := client.SelectConfig(ctx, sel); err != nil {
		t.Fatalf("SelectConfig: %v", err)
	}

	draft, err := client.DraftAgent(ctx, &api.DraftRequest{
		AgentId:         "ops",
		ExpectedVersion: 1,
		Config: &api.Configuration{
			Model:        "example",
			SystemPrompt: "New",
		},
	})
	if err != nil {
		t.Fatalf("DraftAgent: %v", err)
	}
	if draft.Version != 2 || draft.Status != api.Revision_DRAFT {
		t.Fatalf("unexpected draft: version=%d status=%v", draft.Version, draft.Status)
	}

	got, err := client.GetAgent(ctx, &api.VersionRequest{AgentId: "ops"})
	if err != nil {
		t.Fatalf("GetAgent(latest): %v", err)
	}
	if !proto.Equal(got, draft) {
		t.Fatalf("GetAgent mismatch:\ngot:  %v\nwant: %v", got, draft)
	}

	listed, err := client.ListAgents(ctx, &api.ListRequest{})
	if err != nil {
		t.Fatalf("ListAgents: %v", err)
	}
	if len(listed.Agents) != 1 || !proto.Equal(listed.Agents[0], draft) {
		t.Fatalf("ListAgents mismatch: got %v, want [%v]", listed.Agents, draft)
	}

	resolved, err := client.ResolveAgent(ctx, &api.ResolveRequest{
		Selector: &api.ResolveRequest_AgentId{AgentId: "ops"},
	})
	if err != nil {
		t.Fatalf("ResolveAgent(ops): %v", err)
	}
	if resolved.Version != 1 {
		t.Fatalf("draft replaced published version: got %d, want 1", resolved.Version)
	}

	if _, err := client.PublishAgent(ctx, &api.VersionRequest{AgentId: "ops", Version: 2}); err != nil {
		t.Fatalf("PublishAgent(2): %v", err)
	}
	resolved, err = client.ResolveAgent(ctx, &api.ResolveRequest{
		Selector: &api.ResolveRequest_AgentId{AgentId: "ops"},
	})
	if err != nil {
		t.Fatalf("ResolveAgent(ops after v2 publish): %v", err)
	}
	if resolved.Version != 2 {
		t.Fatalf("expected published version 2, got %d", resolved.Version)
	}

	active, err := client.ResolveAgent(ctx, &api.ResolveRequest{
		Selector: &api.ResolveRequest_System{System: "billing"},
	})
	if err != nil {
		t.Fatalf("ResolveAgent(system=billing): %v", err)
	}
	if active.Version != 1 {
		t.Fatalf("expected pinned system version 1, got %d", active.Version)
	}
	if !proto.Equal(active.Config, first.Config) {
		t.Fatalf("pinned config mismatch:\ngot:  %v\nwant: %v", active.Config, first.Config)
	}
}

func TestDuplicateAndInvalid(t *testing.T) {
	client := startCompatServer(t, []string{"example", "other"})
	ctx := context.Background()

	createOpsAgent(t, client)

	_, err := client.CreateAgent(ctx, &api.CreateRequest{
		AgentId: "ops",
		Config:  &api.Configuration{Model: "example", SystemPrompt: "X"},
	})
	assertCode(t, err, codes.AlreadyExists)

	_, err = client.CreateAgent(ctx, &api.CreateRequest{
		AgentId: "bad",
		Config: &api.Configuration{
			Model:        "example",
			SystemPrompt: "x",
			Access:       []*api.ToolAccess{{Server: "workspace", Tools: []string{"*"}}},
		},
	})
	assertCode(t, err, codes.InvalidArgument)

	_, err = client.PublishAgent(ctx, &api.VersionRequest{AgentId: "ops", Version: 4})
	assertCode(t, err, codes.Aborted)
}

func TestConcurrentEdits(t *testing.T) {
	client := startCompatServer(t, []string{"example", "other"})
	createOpsAgent(t, client)

	const workers = 16
	results := make(chan codes.Code, workers)
	start := make(chan struct{})
	var wg sync.WaitGroup

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			<-start
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, err := client.DraftAgent(ctx, &api.DraftRequest{
				AgentId:         "ops",
				ExpectedVersion: 1,
				Config: &api.Configuration{
					Model:        "example",
					SystemPrompt: string(rune('a' + (id % 26))),
				},
			})
			results <- status.Code(err)
		}(i)
	}

	close(start)
	wg.Wait()
	close(results)

	counts := make(map[codes.Code]int)
	for c := range results {
		counts[c]++
	}
	if counts[codes.OK] != 1 || counts[codes.Aborted] != workers-1 {
		t.Fatalf("expected 1 OK and %d ABORTED, got %v", workers-1, counts)
	}

	latest, err := client.GetAgent(context.Background(), &api.VersionRequest{AgentId: "ops"})
	if err != nil {
		t.Fatalf("GetAgent(latest): %v", err)
	}
	if latest.Version != 2 {
		t.Fatalf("expected latest version 2 after concurrent race, got %d", latest.Version)
	}
}

func TestPartialUpdateHistoryAndRestore(t *testing.T) {
	client := startCompatServer(t, []string{"example", "other"})
	ctx := context.Background()

	createOpsAgent(t, client)
	first, err := client.PublishAgent(ctx, &api.VersionRequest{AgentId: "ops", Version: 1})
	if err != nil {
		t.Fatalf("PublishAgent(1): %v", err)
	}
	if first.Config.MaxCompletionTokens != 2048 {
		t.Fatalf("expected default max_completion_tokens=2048, got %d", first.Config.MaxCompletionTokens)
	}

	zeroTemp := 0.0
	zeroSeed := int32(0)
	topP := 0.8
	change := &api.UpdateRequest{
		AgentId:         "ops",
		ExpectedVersion: 1,
		Fields:          []string{"temperature", "seed", "top_p", "access"},
		Config: &api.Configuration{
			Temperature: &zeroTemp,
			Seed:        &zeroSeed,
			TopP:        &topP,
		},
	}

	draft, err := client.UpdateAgent(ctx, change)
	if err != nil {
		t.Fatalf("UpdateAgent: %v", err)
	}
	if draft.Config.Temperature == nil || *draft.Config.Temperature != 0.0 {
		t.Fatalf("expected explicit temperature=0.0, got %v", draft.Config.Temperature)
	}
	if draft.Config.Seed == nil || *draft.Config.Seed != 0 {
		t.Fatalf("expected explicit seed=0, got %v", draft.Config.Seed)
	}
	if draft.Config.TopP == nil || *draft.Config.TopP != 0.8 {
		t.Fatalf("expected top_p=0.8, got %v", draft.Config.TopP)
	}
	if draft.Config.Model != "example" {
		t.Fatalf("expected model preserved as example, got %q", draft.Config.Model)
	}
	if draft.Config.SystemPrompt != first.Config.SystemPrompt {
		t.Fatalf("expected system_prompt preserved")
	}
	if len(draft.Config.Access) != 0 {
		t.Fatalf("expected access cleared, got %v", draft.Config.Access)
	}

	// Re-applying with stale expected_version must fail with ABORTED.
	_, err = client.UpdateAgent(ctx, change)
	assertCode(t, err, codes.Aborted)

	// Published revision must remain unchanged.
	resolved, err := client.ResolveAgent(ctx, &api.ResolveRequest{
		Selector: &api.ResolveRequest_AgentId{AgentId: "ops"},
	})
	if err != nil {
		t.Fatalf("ResolveAgent(ops): %v", err)
	}
	if !proto.Equal(resolved, first) {
		t.Fatalf("published revision changed:\ngot:  %v\nwant: %v", resolved, first)
	}

	// RestoreVersion creates a new draft without altering published revision.
	restored, err := client.RestoreVersion(ctx, &api.RestoreRequest{
		AgentId:         "ops",
		ExpectedVersion: 2,
		SourceVersion:   1,
	})
	if err != nil {
		t.Fatalf("RestoreVersion: %v", err)
	}
	if restored.Version != 3 || restored.Status != api.Revision_DRAFT {
		t.Fatalf("unexpected restored revision: version=%d status=%v", restored.Version, restored.Status)
	}
	if !proto.Equal(restored.Config, first.Config) {
		t.Fatalf("restored config mismatch:\ngot:  %v\nwant: %v", restored.Config, first.Config)
	}

	history, err := client.ListVersions(ctx, &api.HistoryRequest{AgentId: "ops"})
	if err != nil {
		t.Fatalf("ListVersions: %v", err)
	}
	versions := make([]uint32, 0, len(history.Agents))
	for _, r := range history.Agents {
		versions = append(versions, r.Version)
	}
	wantVersions := []uint32{3, 2, 1}
	if !slices.Equal(versions, wantVersions) {
		t.Fatalf("expected history %v, got %v", wantVersions, versions)
	}
}

func TestCatalogAndInvalidSettings(t *testing.T) {
	// Deliberately unsorted and containing duplicates to verify catalog normalization.
	client := startCompatServer(t, []string{"other", "example", "other", "  example  "})
	ctx := context.Background()

	models, err := client.ListModels(ctx, &api.ModelQuery{})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	wantModels := []string{"example", "other"}
	if !slices.Equal(models.Models, wantModels) {
		t.Fatalf("expected models %v, got %v", wantModels, models.Models)
	}

	badTopP := 1.1
	negTemp := -1.0
	nanPenalty := math.NaN()
	infPenalty := math.Inf(1)

	cases := []struct {
		name string
		cfg  *api.Configuration
	}{
		{
			name: "empty model",
			cfg:  &api.Configuration{Model: "", SystemPrompt: "Test"},
		},
		{
			name: "unavailable model",
			cfg:  &api.Configuration{Model: "unavailable", SystemPrompt: "Test"},
		},
		{
			name: "top_p > 1",
			cfg:  &api.Configuration{Model: "example", SystemPrompt: "Test", TopP: &badTopP},
		},
		{
			name: "negative temperature",
			cfg:  &api.Configuration{Model: "example", SystemPrompt: "Test", Temperature: &negTemp},
		},
		{
			name: "NaN frequency_penalty",
			cfg:  &api.Configuration{Model: "example", SystemPrompt: "Test", FrequencyPenalty: &nanPenalty},
		},
		{
			name: "Inf presence_penalty",
			cfg:  &api.Configuration{Model: "example", SystemPrompt: "Test", PresencePenalty: &infPenalty},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := client.CreateAgent(ctx, &api.CreateRequest{
				AgentId: "test",
				Config:  tc.cfg,
			})
			assertCode(t, err, codes.InvalidArgument)
		})
	}
}

func TestImplicitUpdateAndExplicitClear(t *testing.T) {
	client := startCompatServer(t, []string{"example", "other"})
	ctx := context.Background()

	createOpsAgent(t, client)

	zeroTemp := 0.0
	zeroSeed := int32(0)
	draft, err := client.UpdateAgent(ctx, &api.UpdateRequest{
		AgentId:         "ops",
		ExpectedVersion: 1,
		Config: &api.Configuration{
			Temperature: &zeroTemp,
			Seed:        &zeroSeed,
			Model:       "other",
		},
	})
	if err != nil {
		t.Fatalf("implicit UpdateAgent: %v", err)
	}
	if draft.Config.Model != "other" {
		t.Fatalf("expected model=other, got %q", draft.Config.Model)
	}
	if draft.Config.Seed == nil || *draft.Config.Seed != 0 {
		t.Fatalf("expected seed=0 present, got %v", draft.Config.Seed)
	}
	if draft.Config.Temperature == nil || *draft.Config.Temperature != 0.0 {
		t.Fatalf("expected temperature=0.0 present, got %v", draft.Config.Temperature)
	}

	cleared, err := client.UpdateAgent(ctx, &api.UpdateRequest{
		AgentId:         "ops",
		ExpectedVersion: 2,
		Fields:          []string{"seed", "access"},
	})
	if err != nil {
		t.Fatalf("explicit clear UpdateAgent: %v", err)
	}
	if cleared.Config.Seed != nil {
		t.Fatalf("expected seed cleared, got %v", *cleared.Config.Seed)
	}
	if len(cleared.Config.Access) != 0 {
		t.Fatalf("expected access cleared, got %v", cleared.Config.Access)
	}
	if cleared.Config.Temperature == nil || *cleared.Config.Temperature != 0.0 {
		t.Fatalf("expected temperature=0.0 preserved, got %v", cleared.Config.Temperature)
	}

	_, err = client.ResolveAgent(ctx, &api.ResolveRequest{
		Selector: &api.ResolveRequest_AgentId{AgentId: "ops"},
		Version:  3,
	})
	assertCode(t, err, codes.NotFound)
}

func TestResolveExplicitVersionAndSystemRejection(t *testing.T) {
	client := startCompatServer(t, []string{"example", "other"})
	ctx := context.Background()

	createOpsAgent(t, client)
	v1, err := client.PublishAgent(ctx, &api.VersionRequest{AgentId: "ops", Version: 1})
	if err != nil {
		t.Fatalf("PublishAgent(1): %v", err)
	}
	if _, err := client.SelectConfig(ctx, &api.Selection{System: "billing", AgentId: "ops", Version: 1}); err != nil {
		t.Fatalf("SelectConfig: %v", err)
	}

	if _, err := client.DraftAgent(ctx, &api.DraftRequest{
		AgentId:         "ops",
		ExpectedVersion: 1,
		Config:          &api.Configuration{Model: "other", SystemPrompt: "v2 prompt"},
	}); err != nil {
		t.Fatalf("DraftAgent(2): %v", err)
	}
	if _, err := client.PublishAgent(ctx, &api.VersionRequest{AgentId: "ops", Version: 2}); err != nil {
		t.Fatalf("PublishAgent(2): %v", err)
	}

	// agent_id + explicit published version (used by agent-service/runtime/model/service.py)
	gotV1, err := client.ResolveAgent(ctx, &api.ResolveRequest{
		Selector: &api.ResolveRequest_AgentId{AgentId: "ops"},
		Version:  1,
	})
	if err != nil {
		t.Fatalf("ResolveAgent(agent_id=ops, version=1): %v", err)
	}
	if !proto.Equal(gotV1, v1) {
		t.Fatalf("explicit version mismatch:\ngot:  %v\nwant: %v", gotV1, v1)
	}

	// system + explicit version must be rejected with INVALID_ARGUMENT.
	_, err = client.ResolveAgent(ctx, &api.ResolveRequest{
		Selector: &api.ResolveRequest_System{System: "billing"},
		Version:  1,
	})
	assertCode(t, err, codes.InvalidArgument)

	// Missing selector must be rejected with INVALID_ARGUMENT.
	_, err = client.ResolveAgent(ctx, &api.ResolveRequest{})
	assertCode(t, err, codes.InvalidArgument)
}

func TestExamplesCreateAndUpdateJSON(t *testing.T) {
	client := startCompatServer(t, []string{"example-model"})
	ctx := context.Background()
	root := repoRoot(t)

	createBytes, err := os.ReadFile(filepath.Join(root, "examples", "create.json"))
	if err != nil {
		t.Fatalf("read examples/create.json: %v", err)
	}
	var createReq api.CreateRequest
	if err := protojson.Unmarshal(createBytes, &createReq); err != nil {
		t.Fatalf("protojson.Unmarshal create.json: %v", err)
	}

	created, err := client.CreateAgent(ctx, &createReq)
	if err != nil {
		t.Fatalf("CreateAgent from create.json: %v", err)
	}
	if created.AgentId != "ops" || created.Version != 1 || created.Status != api.Revision_DRAFT {
		t.Fatalf("unexpected created revision: %v", created)
	}
	if created.Config.Temperature == nil || *created.Config.Temperature != 0 {
		t.Fatalf("expected temperature=0 from create.json, got %v", created.Config.Temperature)
	}
	if created.Config.Seed == nil || *created.Config.Seed != 42 {
		t.Fatalf("expected seed=42 from create.json, got %v", created.Config.Seed)
	}

	updateBytes, err := os.ReadFile(filepath.Join(root, "examples", "update.json"))
	if err != nil {
		t.Fatalf("read examples/update.json: %v", err)
	}
	var updateReq api.UpdateRequest
	if err := protojson.Unmarshal(updateBytes, &updateReq); err != nil {
		t.Fatalf("protojson.Unmarshal update.json: %v", err)
	}

	updated, err := client.UpdateAgent(ctx, &updateReq)
	if err != nil {
		t.Fatalf("UpdateAgent from update.json: %v", err)
	}
	if updated.Version != 2 || updated.Status != api.Revision_DRAFT {
		t.Fatalf("unexpected updated revision: %v", updated)
	}
	if updated.Config.Temperature == nil || *updated.Config.Temperature != 0.2 {
		t.Fatalf("expected temperature=0.2 from update.json, got %v", updated.Config.Temperature)
	}
	if updated.Config.MaxCompletionTokens != 1500 {
		t.Fatalf("expected max_completion_tokens=1500, got %d", updated.Config.MaxCompletionTokens)
	}
	if updated.Config.Model != "example-model" {
		t.Fatalf("expected model preserved as example-model, got %q", updated.Config.Model)
	}
	if updated.Config.Seed == nil || *updated.Config.Seed != 42 {
		t.Fatalf("expected seed=42 preserved, got %v", updated.Config.Seed)
	}
	if len(updated.Config.Access) != 1 || updated.Config.Access[0].Server != "workspace" {
		t.Fatalf("expected access preserved, got %v", updated.Config.Access)
	}
}
