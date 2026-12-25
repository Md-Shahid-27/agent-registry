package v1

import (
	"slices"
	"testing"

	api "github.com/Md-Shahid-27/agent-registry/api/registry/v1"
	"github.com/Md-Shahid-27/agent-registry/internal/data/cache"
	"github.com/Md-Shahid-27/agent-registry/internal/data/repository"
	svc "github.com/Md-Shahid-27/agent-registry/internal/service/registry"
)

func TestCloneAndCompare(t *testing.T) {
	ctx := t.Context()
	app, err := svc.New(repository.NewMemoryRepository(), cache.NewModelCatalog([]string{"test"}, false))
	if err != nil {
		t.Fatal(err)
	}
	s := New(app)
	cfg := &api.Configuration{Model: "test", SystemPrompt: "a", Access: []*api.ToolAccess{{Server: "db", Tools: []string{"read"}}}}
	if _, err := s.CreateAgent(ctx, &api.CreateRequest{AgentId: "source", Config: cfg}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PublishAgent(ctx, &api.VersionRequest{AgentId: "source", Version: 1}); err != nil {
		t.Fatal(err)
	}
	cfg.Seed = new(int32)
	cfg.Access = nil
	if _, err := s.DraftAgent(ctx, &api.DraftRequest{AgentId: "source", ExpectedVersion: 1, Config: cfg}); err != nil {
		t.Fatal(err)
	}
	diff, err := s.CompareVersions(ctx, &api.CompareRequest{AgentId: "source", FromVersion: 1, ToVersion: 2})
	if err != nil || !slices.Equal(diff.ChangedFields, []string{"access", "seed"}) {
		t.Fatalf("diff %v: %v", diff, err)
	}
	for i, target := range []string{"safe", "trusted"} {
		req := &api.CloneRequest{AgentId: "source", SourceVersion: 1, TargetAgentId: target, CopyAccess: i == 1}
		rev, err := s.CloneAgent(ctx, req)
		if err != nil || rev.Version != 1 || rev.Status != api.Revision_DRAFT || len(rev.Config.Access) != i || rev.Config.Seed != nil {
			t.Fatalf("clone %v: %v", rev, err)
		}
		if _, err := s.CloneAgent(ctx, req); err == nil {
			t.Fatal("overwrote target")
		}
	}
	if _, err := s.CloneAgent(ctx, &api.CloneRequest{AgentId: "source", TargetAgentId: "other"}); err == nil {
		t.Fatal("accepted implicit version")
	}
}
