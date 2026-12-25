package integration_test

import (
	"context"
	"errors"
	"testing"

	"github.com/Md-Shahid-27/agent-registry/internal/data/repository"
	"github.com/Md-Shahid-27/agent-registry/internal/domain/agent"
	domerr "github.com/Md-Shahid-27/agent-registry/internal/domain/errors"
	domreg "github.com/Md-Shahid-27/agent-registry/internal/domain/registry"
)

func TestMemoryLifecycleStorage(t *testing.T) {
	verifyLifecycleStorage(t, repository.NewMemoryRepository())
}

func verifyLifecycleStorage(t *testing.T, repo interface {
	domreg.Repository
	domreg.LifecycleRepository
}) {
	t.Helper()
	ctx := domreg.WithActor(t.Context(), "admin")
	cfg := agent.Normalize(agent.Configuration{Model: "example", SystemPrompt: "private"})
	const id = "lifecycle"
	err := repo.WithinTx(ctx, func(ctx context.Context, tx domreg.Tx) error {
		if err := tx.CreateHead(ctx, id); err != nil {
			return err
		}
		if _, err := tx.InsertDraft(ctx, id, 1, cfg); err != nil {
			return err
		}
		if _, err := tx.Publish(ctx, id, 1); err != nil {
			return err
		}
		if err := tx.Pin(ctx, "system", id, 1); err != nil {
			return err
		}
		if err := tx.AdvanceHead(ctx, id); err != nil {
			return err
		}
		_, err := tx.InsertDraft(ctx, id, 2, cfg)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	rollback := errors.New("rollback")
	err = repo.WithinTx(ctx, func(ctx context.Context, tx domreg.Tx) error {
		if _, err := tx.Publish(ctx, id, 2); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("rollback: %v", err)
	}
	if err := repo.SetArchived(ctx, id, 1, true); !domerr.IsCode(err, domerr.CodeAborted) {
		t.Fatalf("stale archive: %v", err)
	}
	for range 2 {
		if err := repo.SetArchived(ctx, id, 2, true); err != nil {
			t.Fatal(err)
		}
	}
	if archived, err := repo.IsArchived(ctx, id); err != nil || !archived {
		t.Fatalf("archive status: %v %v", archived, err)
	}
	if _, err := repo.ResolveSystem(ctx, "system"); !domerr.IsCode(err, domerr.CodeNotFound) {
		t.Fatalf("archived pin resolved: %v", err)
	}
	for _, v := range []uint32{0, 1} {
		if _, err := repo.GetPublished(ctx, id, v); !domerr.IsCode(err, domerr.CodeNotFound) {
			t.Fatalf("archived v%d resolved: %v", v, err)
		}
	}
	if list, err := repo.ListAgents(ctx, "", 10); err != nil || len(list) != 0 {
		t.Fatalf("active agents: %v %v", list, err)
	}
	if history, err := repo.ListVersions(ctx, id, 0, 10); err != nil || len(history) != 2 || history[0].Status != agent.StatusDraft {
		t.Fatalf("lost history: %v %v", history, err)
	}
	err = repo.WithinTx(ctx, func(ctx context.Context, tx domreg.Tx) error {
		_, err := tx.LockHead(ctx, id)
		return err
	})
	if !domerr.IsCode(err, domerr.CodeNotFound) {
		t.Fatalf("archived edit: %v", err)
	}
	err = repo.WithinTx(ctx, func(ctx context.Context, tx domreg.Tx) error {
		return tx.Pin(ctx, "other", id, 1)
	})
	if !domerr.IsCode(err, domerr.CodeNotFound) {
		t.Fatalf("archived selection: %v", err)
	}
	if err := repo.SetArchived(ctx, id, 2, false); err != nil {
		t.Fatal(err)
	}
	if active, err := repo.ResolveSystem(ctx, "system"); err != nil || active.Version != 1 {
		t.Fatalf("pin lost: %v %v", active, err)
	}
	first, err := repo.ListAudit(ctx, id, 0, 2)
	if err != nil || len(first) != 2 {
		t.Fatalf("first audit page: %v %v", first, err)
	}
	next, err := repo.ListAudit(ctx, id, first[1].ID, 10)
	if err != nil || len(next) != 4 {
		t.Fatalf("next audit page: %v %v", next, err)
	}
	events := append(first, next...)
	for i, action := range []string{"unarchive", "archive", "draft", "select", "publish", "create"} {
		e := events[i]
		if e.Action != action || e.Actor != "admin" || e.CreatedAt.IsZero() || e.AgentID != id || e.ID <= 0 {
			t.Fatalf("unexpected audit entry: %+v", e)
		}
	}
	if events[3].System != "system" || events[3].Version != 1 {
		t.Fatalf("selection metadata: %+v", events[3])
	}
}
