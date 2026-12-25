package repository

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/Md-Shahid-27/agent-registry/internal/data/persistence"
	"github.com/Md-Shahid-27/agent-registry/internal/domain/agent"
	domerr "github.com/Md-Shahid-27/agent-registry/internal/domain/errors"
	domreg "github.com/Md-Shahid-27/agent-registry/internal/domain/registry"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/protobuf/encoding/protowire"
)

func TestCodecRoundTripPreservesPresenceAndDropsUnknownFields(t *testing.T) {
	zeroF := 0.0
	zeroI := int32(0)
	topP := 0.9
	cfg := agent.Configuration{
		SystemPrompt:        "You are helpful.",
		Model:               "gpt-4o",
		MaxSteps:            12,
		TimeoutSeconds:      60,
		Temperature:         &zeroF,
		TopP:                &topP,
		Seed:                &zeroI,
		MaxCompletionTokens: 1024,
		FrequencyPenalty:    nil,
		PresencePenalty:     &zeroF,
		MaxTaskChars:        4000,
		ToolOutputChars:     8000,
		Access: []agent.ToolAccess{
			{Server: "fs", Tools: []string{"read", "list"}},
			{Server: "empty_srv", Tools: nil},
		},
	}

	raw, err := MarshalConfig(cfg)
	if err != nil {
		t.Fatalf("MarshalConfig failed: %v", err)
	}

	// Append an unknown protobuf field (field number 99, varint 42).
	withUnknown := protowire.AppendTag(raw, 99, protowire.VarintType)
	withUnknown = protowire.AppendVarint(withUnknown, 42)

	got, err := UnmarshalConfig(withUnknown)
	if err != nil {
		t.Fatalf("UnmarshalConfig failed: %v", err)
	}

	if got.SystemPrompt != cfg.SystemPrompt || got.Model != cfg.Model {
		t.Fatalf("prompt/model mismatch: got %+v", got)
	}
	if got.Temperature == nil || *got.Temperature != 0.0 {
		t.Fatalf("Temperature = %v, want explicit 0.0", got.Temperature)
	}
	if got.TopP == nil || *got.TopP != 0.9 {
		t.Fatalf("TopP = %v, want 0.9", got.TopP)
	}
	if got.Seed == nil || *got.Seed != 0 {
		t.Fatalf("Seed = %v, want explicit 0", got.Seed)
	}
	if got.FrequencyPenalty != nil {
		t.Fatalf("FrequencyPenalty = %v, want nil", *got.FrequencyPenalty)
	}
	if got.PresencePenalty == nil || *got.PresencePenalty != 0.0 {
		t.Fatalf("PresencePenalty = %v, want explicit 0.0", got.PresencePenalty)
	}
	if len(got.Access) != 2 || !slices.Equal(got.Access[0].Tools, []string{"read", "list"}) || len(got.Access[1].Tools) != 0 {
		t.Fatalf("Access mismatch: %+v", got.Access)
	}

	// Re-marshaling must drop the unknown field.
	remarshaled, err := MarshalConfig(got)
	if err != nil {
		t.Fatalf("re-MarshalConfig failed: %v", err)
	}
	if len(remarshaled) != len(raw) {
		t.Fatalf("unknown field was not dropped: got %d bytes, want %d", len(remarshaled), len(raw))
	}
}

func TestCodecCorruptBytesAndInvalidVersion(t *testing.T) {
	if _, err := UnmarshalConfig([]byte{0xff, 0xff, 0xff}); !domerr.IsCode(err, domerr.CodeDataLoss) {
		t.Fatalf("corrupt bytes error = %v, want CodeDataLoss", err)
	}
	if _, err := toDomainRevision(persistence.Revision{AgentID: "a", Version: 0}); !domerr.IsCode(err, domerr.CodeDataLoss) {
		t.Fatalf("version 0 error = %v, want CodeDataLoss", err)
	}
	if _, err := toDomainRevision(persistence.Revision{AgentID: "a", Version: int64(agent.MaxVersion) + 1}); !domerr.IsCode(err, domerr.CodeDataLoss) {
		t.Fatalf("overflow version error = %v, want CodeDataLoss", err)
	}
}

func TestMapPGError(t *testing.T) {
	if got := mapPGError(nil); got != nil {
		t.Fatalf("mapPGError(nil) = %v, want nil", got)
	}

	existing := domerr.InvalidArgument(domerr.ReasonInvalidAgentID, "bad")
	if got := mapPGError(existing); got != existing {
		t.Fatalf("domain error should pass through unchanged, got %v", got)
	}

	if got := mapPGError(context.Canceled); !errors.Is(got, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", got)
	}
	if got := mapPGError(context.DeadlineExceeded); !errors.Is(got, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got %v", got)
	}

	noRows := mapPGError(pgx.ErrNoRows)
	if !domerr.IsCode(noRows, domerr.CodeNotFound) || domerr.ReasonOf(noRows) != domerr.ReasonNotFound {
		t.Fatalf("ErrNoRows mapped to %v", noRows)
	}

	agentNoRows := mapPGErrorWithNotFound(pgx.ErrNoRows, domerr.ReasonAgentNotFound, "Agent not found")
	if !domerr.IsCode(agentNoRows, domerr.CodeNotFound) || domerr.ReasonOf(agentNoRows) != domerr.ReasonAgentNotFound {
		t.Fatalf("agent ErrNoRows mapped to %v", agentNoRows)
	}

	dupHead := mapPGError(&pgconn.PgError{Code: pgUniqueViolation, ConstraintName: pgAgentHeadsPKeyName})
	if !domerr.IsCode(dupHead, domerr.CodeAlreadyExists) || domerr.ReasonOf(dupHead) != domerr.ReasonAgentExists {
		t.Fatalf("agent_heads_pkey 23505 mapped to %v", dupHead)
	}

	dupOther := mapPGError(&pgconn.PgError{Code: pgUniqueViolation, ConstraintName: "revisions_pkey"})
	if !domerr.IsCode(dupOther, domerr.CodeAborted) || domerr.ReasonOf(dupOther) != domerr.ReasonStaleVersion {
		t.Fatalf("other 23505 mapped to %v", dupOther)
	}

	other := mapPGError(errors.New("connection reset"))
	if !domerr.IsCode(other, domerr.CodeUnavailable) || domerr.ReasonOf(other) != domerr.ReasonStorageUnavailable {
		t.Fatalf("generic error mapped to %v", other)
	}
}

func TestMemoryRepositoryCRUDAndRollback(t *testing.T) {
	ctx := context.Background()
	repo := NewMemoryRepository()

	temp := 0.5
	cfgV1 := agent.Configuration{
		SystemPrompt: "v1",
		Model:        "gpt-4o",
		Temperature:  &temp,
		Access:       []agent.ToolAccess{{Server: "fs", Tools: []string{"read"}}},
	}

	// Create head + draft v1.
	err := repo.WithinTx(ctx, func(ctx context.Context, tx domreg.Tx) error {
		if err := tx.CreateHead(ctx, "alpha"); err != nil {
			return err
		}
		rev, err := tx.InsertDraft(ctx, "alpha", 1, cfgV1)
		if err != nil {
			return err
		}
		if rev.Status != agent.StatusDraft || rev.Version != 1 {
			t.Fatalf("unexpected draft: %+v", rev)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("create alpha failed: %v", err)
	}

	// Duplicate CreateHead -> AlreadyExists.
	err = repo.WithinTx(ctx, func(ctx context.Context, tx domreg.Tx) error {
		return tx.CreateHead(ctx, "alpha")
	})
	if !domerr.IsCode(err, domerr.CodeAlreadyExists) {
		t.Fatalf("duplicate CreateHead = %v, want AlreadyExists", err)
	}

	// LockHead missing -> NotFound.
	err = repo.WithinTx(ctx, func(ctx context.Context, tx domreg.Tx) error {
		_, err := tx.LockHead(ctx, "missing")
		return err
	})
	if !domerr.IsCode(err, domerr.CodeNotFound) || domerr.ReasonOf(err) != domerr.ReasonAgentNotFound {
		t.Fatalf("missing LockHead = %v, want NotFound/AgentNotFound", err)
	}

	// Failed transaction must roll back cleanly.
	sentinel := errors.New("abort tx")
	err = repo.WithinTx(ctx, func(ctx context.Context, tx domreg.Tx) error {
		if err := tx.AdvanceHead(ctx, "alpha"); err != nil {
			return err
		}
		if _, err := tx.InsertDraft(ctx, "alpha", 2, agent.Configuration{SystemPrompt: "rolled-back"}); err != nil {
			return err
		}
		if _, err := tx.Publish(ctx, "alpha", 1); err != nil {
			return err
		}
		if err := tx.Pin(ctx, "prod", "alpha", 1); err != nil {
			return err
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected sentinel error, got %v", err)
	}

	got, err := repo.GetRevision(ctx, "alpha", 0)
	if err != nil {
		t.Fatalf("GetRevision after rollback failed: %v", err)
	}
	if got.Version != 1 || got.Status != agent.StatusDraft {
		t.Fatalf("rollback leaked state: %+v", got)
	}
	if _, err := repo.GetPublished(ctx, "alpha", 0); !domerr.IsCode(err, domerr.CodeNotFound) {
		t.Fatalf("expected no published revision after rollback, got %v", err)
	}
	if _, err := repo.ResolveSystem(ctx, "prod"); !domerr.IsCode(err, domerr.CodeNotFound) {
		t.Fatalf("expected no pin after rollback, got %v", err)
	}

	// Mutation isolation: modifying returned revision must not affect store.
	got.Config.SystemPrompt = "mutated"
	*got.Config.Temperature = 9.9
	got.Config.Access[0].Tools[0] = "delete"
	again, err := repo.GetRevision(ctx, "alpha", 1)
	if err != nil {
		t.Fatalf("GetRevision failed: %v", err)
	}
	if again.Config.SystemPrompt != "v1" || *again.Config.Temperature != 0.5 || again.Config.Access[0].Tools[0] != "read" {
		t.Fatalf("store mutated through returned revision: %+v", again.Config)
	}

	// Publish v1, pin prod, draft v2 (unpublished), verify FindPublished & ResolveSystem.
	err = repo.WithinTx(ctx, func(ctx context.Context, tx domreg.Tx) error {
		pub, err := tx.Publish(ctx, "alpha", 1)
		if err != nil {
			return err
		}
		if pub.Status != agent.StatusPublished {
			t.Fatalf("expected published, got %v", pub.Status)
		}
		if err := tx.Pin(ctx, "prod", "alpha", 1); err != nil {
			return err
		}
		if err := tx.AdvanceHead(ctx, "alpha"); err != nil {
			return err
		}
		if _, err := tx.InsertDraft(ctx, "alpha", 2, agent.Configuration{SystemPrompt: "v2"}); err != nil {
			return err
		}
		latest, err := tx.FindRevision(ctx, "alpha", 0)
		if err != nil || latest.Version != 2 {
			t.Fatalf("tx.FindRevision latest = %+v, %v", latest, err)
		}
		latestPub, err := tx.FindPublished(ctx, "alpha", 0)
		if err != nil || latestPub.Version != 1 {
			t.Fatalf("tx.FindPublished latest = %+v, %v", latestPub, err)
		}
		pinned, err := tx.ResolveSystem(ctx, "prod")
		if err != nil || pinned.Version != 1 {
			t.Fatalf("tx.ResolveSystem prod = %+v, %v", pinned, err)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("publish/pin/draft failed: %v", err)
	}

	// ListVersions descending & pagination.
	page1, err := repo.ListVersions(ctx, "alpha", 0, 1)
	if err != nil || len(page1) != 1 || page1[0].Version != 2 {
		t.Fatalf("ListVersions page1 = %+v, %v", page1, err)
	}
	page2, err := repo.ListVersions(ctx, "alpha", 2, 10)
	if err != nil || len(page2) != 1 || page2[0].Version != 1 {
		t.Fatalf("ListVersions page2 = %+v, %v", page2, err)
	}
}

func TestMemoryRepositoryListAgentsOrderingAndPagination(t *testing.T) {
	ctx := context.Background()
	repo := NewMemoryRepository()

	for _, id := range []string{"zeta", "alpha", "beta", "mid"} {
		err := repo.WithinTx(ctx, func(ctx context.Context, tx domreg.Tx) error {
			if err := tx.CreateHead(ctx, id); err != nil {
				return err
			}
			_, err := tx.InsertDraft(ctx, id, 1, agent.Configuration{SystemPrompt: id})
			return err
		})
		if err != nil {
			t.Fatalf("seed %s failed: %v", id, err)
		}
	}

	page1, err := repo.ListAgents(ctx, "", 2)
	if err != nil {
		t.Fatalf("ListAgents page1 failed: %v", err)
	}
	if len(page1) != 2 || page1[0].AgentID != "alpha" || page1[1].AgentID != "beta" {
		t.Fatalf("ListAgents page1 = %+v, want [alpha beta]", page1)
	}

	page2, err := repo.ListAgents(ctx, "beta", 2)
	if err != nil {
		t.Fatalf("ListAgents page2 failed: %v", err)
	}
	if len(page2) != 2 || page2[0].AgentID != "mid" || page2[1].AgentID != "zeta" {
		t.Fatalf("ListAgents page2 = %+v, want [mid zeta]", page2)
	}
}

func TestMemoryRepositoryConcurrency(t *testing.T) {
	ctx := context.Background()
	repo := NewMemoryRepository()

	if err := repo.WithinTx(ctx, func(ctx context.Context, tx domreg.Tx) error {
		if err := tx.CreateHead(ctx, "shared"); err != nil {
			return err
		}
		_, err := tx.InsertDraft(ctx, "shared", 1, agent.Configuration{SystemPrompt: "init"})
		return err
	}); err != nil {
		t.Fatalf("seed failed: %v", err)
	}

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			err := repo.WithinTx(ctx, func(ctx context.Context, tx domreg.Tx) error {
				head, err := tx.LockHead(ctx, "shared")
				if err != nil {
					return err
				}
				if err := tx.AdvanceHead(ctx, "shared"); err != nil {
					return err
				}
				_, err = tx.InsertDraft(ctx, "shared", head+1, agent.Configuration{
					SystemPrompt: fmt.Sprintf("worker-%d", id),
				})
				return err
			})
			if err != nil {
				errs <- err
			}
		}(i)
	}

	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent tx error: %v", err)
	}

	versions, err := repo.ListVersions(ctx, "shared", 0, 50)
	if err != nil {
		t.Fatalf("ListVersions failed: %v", err)
	}
	if len(versions) != workers+1 {
		t.Fatalf("got %d versions, want %d", len(versions), workers+1)
	}
	if versions[0].Version != workers+1 {
		t.Fatalf("latest version = %d, want %d", versions[0].Version, workers+1)
	}
}

func TestMemoryRepositoryPingErrorHook(t *testing.T) {
	repo := NewMemoryRepository()
	if err := repo.Ping(context.Background()); err != nil {
		t.Fatalf("expected nil ping, got %v", err)
	}
	injected := domerr.Unavailable(domerr.ReasonStorageUnavailable, "down")
	repo.SetPingError(injected)
	if err := repo.Ping(context.Background()); !errors.Is(err, injected) {
		t.Fatalf("expected injected error, got %v", err)
	}
	repo.SetPingError(nil)
	if err := repo.Ping(context.Background()); err != nil {
		t.Fatalf("expected cleared ping error, got %v", err)
	}
}
