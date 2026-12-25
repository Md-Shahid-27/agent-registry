package registry_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Md-Shahid-27/agent-registry/internal/domain/agent"
	domerr "github.com/Md-Shahid-27/agent-registry/internal/domain/errors"
	domreg "github.com/Md-Shahid-27/agent-registry/internal/domain/registry"
	svc "github.com/Md-Shahid-27/agent-registry/internal/service/registry"
)

// fakeCatalog is a self-contained thread-safe ModelCatalog for unit tests.
type fakeCatalog struct {
	mu     sync.RWMutex
	models []string
}

func newFakeCatalog(models ...string) *fakeCatalog {
	cp := slices.Clone(models)
	slices.Sort(cp)
	return &fakeCatalog{models: slices.Compact(cp)}
}

func (c *fakeCatalog) Set(models ...string) {
	cp := slices.Clone(models)
	slices.Sort(cp)
	c.mu.Lock()
	c.models = slices.Compact(cp)
	c.mu.Unlock()
}

func (c *fakeCatalog) List() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return slices.Clone(c.models)
}

func (c *fakeCatalog) Contains(model string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if len(c.models) == 0 {
		return true
	}
	return slices.Contains(c.models, model)
}

type pinTarget struct {
	agentID string
	version uint32
}

type repoState struct {
	heads     map[string]uint32
	revisions map[string]map[uint32]*agent.Revision
	pins      map[string]pinTarget
}

func (s *repoState) clone() *repoState {
	out := &repoState{
		heads:     make(map[string]uint32, len(s.heads)),
		revisions: make(map[string]map[uint32]*agent.Revision, len(s.revisions)),
		pins:      make(map[string]pinTarget, len(s.pins)),
	}
	for k, v := range s.heads {
		out.heads[k] = v
	}
	for id, vers := range s.revisions {
		cp := make(map[uint32]*agent.Revision, len(vers))
		for v, rev := range vers {
			cp[v] = rev.Clone()
		}
		out.revisions[id] = cp
	}
	for k, v := range s.pins {
		out.pins[k] = v
	}
	return out
}

// fakeRepo is a self-contained thread-safe Repository with rollback semantics.
type fakeRepo struct {
	mu          sync.Mutex
	state       *repoState
	pingErr     error
	txErr       error
	publishCall atomic.Int32
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{
		state: &repoState{
			heads:     make(map[string]uint32),
			revisions: make(map[string]map[uint32]*agent.Revision),
			pins:      make(map[string]pinTarget),
		},
	}
}

func (r *fakeRepo) WithinTx(ctx context.Context, fn func(ctx context.Context, tx domreg.Tx) error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.txErr != nil {
		return r.txErr
	}
	staged := r.state.clone()
	tx := &fakeTx{state: staged, publishCall: &r.publishCall}
	if err := fn(ctx, tx); err != nil {
		return err
	}
	r.state = staged
	return nil
}

func (r *fakeRepo) GetRevision(_ context.Context, agentID string, version uint32) (*agent.Revision, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return findRev(r.state, agentID, version, false)
}

func (r *fakeRepo) GetPublished(_ context.Context, agentID string, version uint32) (*agent.Revision, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return findRev(r.state, agentID, version, true)
}

func (r *fakeRepo) ResolveSystem(_ context.Context, system string) (*agent.Revision, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	pin, ok := r.state.pins[system]
	if !ok {
		return nil, domerr.NotFound(domerr.ReasonNotFound, "Configuration not found")
	}
	return findRev(r.state, pin.agentID, pin.version, true)
}

func (r *fakeRepo) ListAgents(_ context.Context, afterID string, limit uint32) ([]*agent.Revision, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ids := make([]string, 0, len(r.state.heads))
	for id := range r.state.heads {
		if id > afterID {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	out := make([]*agent.Revision, 0, min(len(ids), int(limit)))
	for _, id := range ids {
		if uint32(len(out)) >= limit {
			break
		}
		head := r.state.heads[id]
		if rev, ok := r.state.revisions[id][head]; ok {
			out = append(out, rev.Clone())
		}
	}
	return out, nil
}

func (r *fakeRepo) ListVersions(_ context.Context, agentID string, beforeVersion uint32, limit uint32) ([]*agent.Revision, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	versMap := r.state.revisions[agentID]
	if len(versMap) == 0 {
		return nil, nil
	}
	vers := make([]uint32, 0, len(versMap))
	for v := range versMap {
		if beforeVersion == 0 || v < beforeVersion {
			vers = append(vers, v)
		}
	}
	slices.SortFunc(vers, func(a, b uint32) int {
		if a > b {
			return -1
		}
		if a < b {
			return 1
		}
		return 0
	})
	out := make([]*agent.Revision, 0, min(len(vers), int(limit)))
	for _, v := range vers {
		if uint32(len(out)) >= limit {
			break
		}
		out = append(out, versMap[v].Clone())
	}
	return out, nil
}

func (r *fakeRepo) Ping(_ context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.pingErr
}

type fakeTx struct {
	state       *repoState
	publishCall *atomic.Int32
}

func (t *fakeTx) CreateHead(_ context.Context, agentID string) error {
	if _, exists := t.state.heads[agentID]; exists {
		return domerr.AlreadyExists(domerr.ReasonAgentExists, "Agent already exists")
	}
	t.state.heads[agentID] = 1
	return nil
}

func (t *fakeTx) LockHead(_ context.Context, agentID string) (uint32, error) {
	head, exists := t.state.heads[agentID]
	if !exists {
		return 0, domerr.NotFound(domerr.ReasonAgentNotFound, "Configuration not found")
	}
	return head, nil
}

func (t *fakeTx) AdvanceHead(_ context.Context, agentID string) error {
	head, exists := t.state.heads[agentID]
	if !exists {
		return domerr.NotFound(domerr.ReasonAgentNotFound, "Configuration not found")
	}
	t.state.heads[agentID] = head + 1
	return nil
}

func (t *fakeTx) InsertDraft(_ context.Context, agentID string, version uint32, cfg agent.Configuration) (*agent.Revision, error) {
	if t.state.revisions[agentID] == nil {
		t.state.revisions[agentID] = make(map[uint32]*agent.Revision)
	}
	rev := &agent.Revision{
		AgentID: agentID,
		Version: version,
		Status:  agent.StatusDraft,
		Config:  cfg.Clone(),
	}
	t.state.revisions[agentID][version] = rev
	return rev.Clone(), nil
}

func (t *fakeTx) Publish(_ context.Context, agentID string, version uint32) (*agent.Revision, error) {
	t.publishCall.Add(1)
	rev, ok := t.state.revisions[agentID][version]
	if !ok {
		return nil, domerr.NotFound(domerr.ReasonNotFound, "Configuration not found")
	}
	rev.Status = agent.StatusPublished
	return rev.Clone(), nil
}

func (t *fakeTx) FindRevision(_ context.Context, agentID string, version uint32) (*agent.Revision, error) {
	return findRev(t.state, agentID, version, false)
}

func (t *fakeTx) FindPublished(_ context.Context, agentID string, version uint32) (*agent.Revision, error) {
	return findRev(t.state, agentID, version, true)
}

func (t *fakeTx) Pin(_ context.Context, system string, agentID string, version uint32) error {
	t.state.pins[system] = pinTarget{agentID: agentID, version: version}
	return nil
}

func (t *fakeTx) ResolveSystem(_ context.Context, system string) (*agent.Revision, error) {
	pin, ok := t.state.pins[system]
	if !ok {
		return nil, domerr.NotFound(domerr.ReasonNotFound, "Configuration not found")
	}
	return findRev(t.state, pin.agentID, pin.version, true)
}

func findRev(state *repoState, agentID string, version uint32, publishedOnly bool) (*agent.Revision, error) {
	vers := state.revisions[agentID]
	if len(vers) == 0 {
		return nil, domerr.NotFound(domerr.ReasonNotFound, "Configuration not found")
	}
	if version > 0 {
		rev, ok := vers[version]
		if !ok || (publishedOnly && rev.Status != agent.StatusPublished) {
			return nil, domerr.NotFound(domerr.ReasonNotFound, "Configuration not found")
		}
		return rev.Clone(), nil
	}
	var best uint32
	for v, rev := range vers {
		if publishedOnly && rev.Status != agent.StatusPublished {
			continue
		}
		if v > best {
			best = v
		}
	}
	if best == 0 {
		return nil, domerr.NotFound(domerr.ReasonNotFound, "Configuration not found")
	}
	return vers[best].Clone(), nil
}

func baseConfig(model string) agent.Configuration {
	return agent.Configuration{
		SystemPrompt: "You are a helpful coding assistant.",
		Model:        model,
	}
}

func f64(v float64) *float64 { return &v }
func i32(v int32) *int32     { return &v }

func TestNewRejectsNilDependencies(t *testing.T) {
	repo := newFakeRepo()
	catalog := newFakeCatalog("gpt-5")

	if _, err := svc.New(nil, catalog); !domerr.IsCode(err, domerr.CodeInvalidArgument) {
		t.Fatalf("expected InvalidArgument for nil repo, got %v", err)
	}
	if _, err := svc.New(repo, nil); !domerr.IsCode(err, domerr.CodeInvalidArgument) {
		t.Fatalf("expected InvalidArgument for nil catalog, got %v", err)
	}
	s, err := svc.New(repo, catalog, svc.WithLogger(nil))
	if err != nil || s == nil {
		t.Fatalf("expected valid service with nil logger option, got (%v, %v)", s, err)
	}
}

func TestEndToEndLifecycle(t *testing.T) {
	ctx := context.Background()
	repo := newFakeRepo()
	catalog := newFakeCatalog("model-a", "model-b")
	s, err := svc.New(repo, catalog)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// ListModels
	if got := s.ListModels(ctx); !slices.Equal(got, []string{"model-a", "model-b"}) {
		t.Fatalf("ListModels = %v, want [model-a model-b]", got)
	}

	// Create (normalizes defaults)
	cfg1 := baseConfig("model-a")
	cfg1.Access = []agent.ToolAccess{{Server: "docs", Tools: []string{"search"}}}
	v1, err := s.Create(ctx, svc.CreateInput{AgentID: "alpha", Config: cfg1})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if v1.Version != 1 || v1.Status != agent.StatusDraft {
		t.Fatalf("unexpected v1: %+v", v1)
	}
	if v1.Config.MaxSteps != agent.DefaultMaxSteps || v1.Config.TimeoutSeconds != agent.DefaultTimeoutSeconds {
		t.Fatalf("defaults not normalized: %+v", v1.Config)
	}

	// Duplicate Create -> AlreadyExists
	if _, err := s.Create(ctx, svc.CreateInput{AgentID: "alpha", Config: cfg1}); !domerr.IsCode(err, domerr.CodeAlreadyExists) {
		t.Fatalf("duplicate Create expected AlreadyExists, got %v", err)
	}

	// Draft -> v2
	cfg2 := baseConfig("model-b")
	cfg2.Temperature = f64(0.5)
	cfg2.Seed = i32(42)
	cfg2.MaxSteps = 20
	v2, err := s.Draft(ctx, svc.DraftInput{AgentID: "alpha", ExpectedVersion: 1, Config: cfg2})
	if err != nil {
		t.Fatalf("Draft: %v", err)
	}
	if v2.Version != 2 || v2.Config.Model != "model-b" || *v2.Config.Temperature != 0.5 || *v2.Config.Seed != 42 {
		t.Fatalf("unexpected v2: %+v", v2)
	}

	// Update with explicit mask: set temperature to explicit 0.0, clear seed, replace access.
	v3, err := s.Update(ctx, svc.UpdateInput{
		AgentID:         "alpha",
		ExpectedVersion: 2,
		Fields:          []string{agent.FieldTemperature, agent.FieldSeed, agent.FieldAccess},
		Config: agent.Configuration{
			Temperature: f64(0.0),
			Access:      []agent.ToolAccess{{Server: "git", Tools: []string{"status"}}},
		},
		Present: map[string]bool{
			agent.FieldTemperature: true,
			agent.FieldAccess:      true,
		},
	})
	if err != nil {
		t.Fatalf("Update explicit: %v", err)
	}
	if v3.Version != 3 || v3.Config.Temperature == nil || *v3.Config.Temperature != 0.0 || v3.Config.Seed != nil {
		t.Fatalf("unexpected v3 presence semantics: %+v", v3.Config)
	}
	if len(v3.Config.Access) != 1 || v3.Config.Access[0].Server != "git" {
		t.Fatalf("unexpected v3 access: %+v", v3.Config.Access)
	}

	// Update with implicit mask (Fields empty): clear access by setting Present with empty slice, update max_steps.
	v4, err := s.Update(ctx, svc.UpdateInput{
		AgentID:         "alpha",
		ExpectedVersion: 3,
		Config:          agent.Configuration{MaxSteps: 5},
		Present: map[string]bool{
			agent.FieldMaxSteps: true,
			agent.FieldAccess:   true,
		},
	})
	if err != nil {
		t.Fatalf("Update implicit/clear: %v", err)
	}
	if v4.Version != 4 || v4.Config.MaxSteps != 5 || len(v4.Config.Access) != 0 {
		t.Fatalf("unexpected v4: %+v", v4.Config)
	}

	// Restore v1 -> v5
	v5, err := s.Restore(ctx, svc.RestoreInput{AgentID: "alpha", ExpectedVersion: 4, SourceVersion: 1})
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if v5.Version != 5 || v5.Config.Model != "model-a" || len(v5.Config.Access) != 1 || v5.Config.Access[0].Server != "docs" {
		t.Fatalf("unexpected v5: %+v", v5.Config)
	}

	// Restore source_version 0 rejected
	if _, err := s.Restore(ctx, svc.RestoreInput{AgentID: "alpha", ExpectedVersion: 5, SourceVersion: 0}); !domerr.IsCode(err, domerr.CodeInvalidArgument) {
		t.Fatalf("Restore source=0 expected InvalidArgument, got %v", err)
	}

	// Publish v5
	pub, err := s.Publish(ctx, svc.VersionInput{AgentID: "alpha", Version: 5})
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	if pub.Status != agent.StatusPublished || pub.Version != 5 {
		t.Fatalf("unexpected published revision: %+v", pub)
	}

	// Get specific and latest
	gotLatest, err := s.Get(ctx, svc.VersionInput{AgentID: "alpha", Version: 0})
	if err != nil || gotLatest.Version != 5 || gotLatest.Status != agent.StatusPublished {
		t.Fatalf("Get latest = (%+v, %v)", gotLatest, err)
	}
	gotV2, err := s.Get(ctx, svc.VersionInput{AgentID: "alpha", Version: 2})
	if err != nil || gotV2.Version != 2 || gotV2.Status != agent.StatusDraft {
		t.Fatalf("Get v2 = (%+v, %v)", gotV2, err)
	}

	// SelectConfig pins system "prod" -> alpha@5
	pinned, err := s.SelectConfig(ctx, svc.SelectInput{System: "prod", AgentID: "alpha", Version: 5})
	if err != nil || pinned.Version != 5 {
		t.Fatalf("SelectConfig = (%+v, %v)", pinned, err)
	}

	// Resolve by agent_id (latest), agent_id+version, and system
	r1, err := s.Resolve(ctx, svc.ResolveInput{Selector: svc.SelectorAgentID, AgentID: "alpha", Version: 0})
	if err != nil || r1.Version != 5 {
		t.Fatalf("Resolve latest = (%+v, %v)", r1, err)
	}
	r2, err := s.Resolve(ctx, svc.ResolveInput{Selector: svc.SelectorAgentID, AgentID: "alpha", Version: 5})
	if err != nil || r2.Version != 5 {
		t.Fatalf("Resolve explicit = (%+v, %v)", r2, err)
	}
	r3, err := s.Resolve(ctx, svc.ResolveInput{Selector: svc.SelectorSystem, System: "prod"})
	if err != nil || r3.AgentID != "alpha" || r3.Version != 5 {
		t.Fatalf("Resolve system = (%+v, %v)", r3, err)
	}

	// Create beta & gamma for ListAgents pagination
	for _, id := range []string{"beta", "gamma"} {
		if _, err := s.Create(ctx, svc.CreateInput{AgentID: id, Config: baseConfig("model-a")}); err != nil {
			t.Fatalf("Create %s: %v", id, err)
		}
	}
	page1, err := s.ListAgents(ctx, svc.ListAgentsInput{Limit: 2})
	if err != nil || len(page1) != 2 || page1[0].AgentID != "alpha" || page1[1].AgentID != "beta" {
		t.Fatalf("ListAgents page1 = (%+v, %v)", page1, err)
	}
	page2, err := s.ListAgents(ctx, svc.ListAgentsInput{AfterID: "beta", Limit: 2})
	if err != nil || len(page2) != 1 || page2[0].AgentID != "gamma" {
		t.Fatalf("ListAgents page2 = (%+v, %v)", page2, err)
	}
	if _, err := s.ListAgents(ctx, svc.ListAgentsInput{Limit: 101}); !domerr.IsCode(err, domerr.CodeInvalidArgument) {
		t.Fatalf("ListAgents limit=101 expected InvalidArgument, got %v", err)
	}

	// ListVersions pagination (descending)
	vPage1, err := s.ListVersions(ctx, svc.ListVersionsInput{AgentID: "alpha", Limit: 2})
	if err != nil || len(vPage1) != 2 || vPage1[0].Version != 5 || vPage1[1].Version != 4 {
		t.Fatalf("ListVersions page1 = (%+v, %v)", vPage1, err)
	}
	vPage2, err := s.ListVersions(ctx, svc.ListVersionsInput{AgentID: "alpha", BeforeVersion: 4, Limit: 2})
	if err != nil || len(vPage2) != 2 || vPage2[0].Version != 3 || vPage2[1].Version != 2 {
		t.Fatalf("ListVersions page2 = (%+v, %v)", vPage2, err)
	}
}

func TestPublishValidatesBeforeCallingTxPublish(t *testing.T) {
	ctx := context.Background()
	repo := newFakeRepo()
	catalog := newFakeCatalog("model-a")
	s, err := svc.New(repo, catalog)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := s.Create(ctx, svc.CreateInput{AgentID: "alpha", Config: baseConfig("model-a")}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	// Remove model-a from catalog after drafting.
	catalog.Set("model-b")

	rev, err := s.Publish(ctx, svc.VersionInput{AgentID: "alpha", Version: 1})
	if rev != nil {
		t.Fatalf("expected nil revision on failed Publish, got %+v", rev)
	}
	if !domerr.IsCode(err, domerr.CodeInvalidArgument) || domerr.ReasonOf(err) != domerr.ReasonModelUnavailable {
		t.Fatalf("expected InvalidArgument/MODEL_UNAVAILABLE, got %v", err)
	}
	if calls := repo.publishCall.Load(); calls != 0 {
		t.Fatalf("expected tx.Publish not to be called when validation fails, got %d calls", calls)
	}
	got, err := s.Get(ctx, svc.VersionInput{AgentID: "alpha", Version: 1})
	if err != nil || got.Status != agent.StatusDraft {
		t.Fatalf("expected revision to remain DRAFT, got (%+v, %v)", got, err)
	}
}

func TestStaleVersionConflicts(t *testing.T) {
	ctx := context.Background()
	repo := newFakeRepo()
	catalog := newFakeCatalog("model-a")
	s, err := svc.New(repo, catalog)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := s.Create(ctx, svc.CreateInput{AgentID: "alpha", Config: baseConfig("model-a")}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := s.Draft(ctx, svc.DraftInput{AgentID: "alpha", ExpectedVersion: 1, Config: baseConfig("model-a")}); err != nil {
		t.Fatalf("Draft: %v", err)
	}

	cases := []struct {
		name string
		fn   func() (*agent.Revision, error)
	}{
		{"Draft", func() (*agent.Revision, error) {
			return s.Draft(ctx, svc.DraftInput{AgentID: "alpha", ExpectedVersion: 1, Config: baseConfig("model-a")})
		}},
		{"Update", func() (*agent.Revision, error) {
			return s.Update(ctx, svc.UpdateInput{
				AgentID:         "alpha",
				ExpectedVersion: 1,
				Config:          agent.Configuration{MaxSteps: 3},
				Present:         map[string]bool{agent.FieldMaxSteps: true},
			})
		}},
		{"Restore", func() (*agent.Revision, error) {
			return s.Restore(ctx, svc.RestoreInput{AgentID: "alpha", ExpectedVersion: 1, SourceVersion: 1})
		}},
		{"Publish", func() (*agent.Revision, error) {
			return s.Publish(ctx, svc.VersionInput{AgentID: "alpha", Version: 1})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rev, err := tc.fn()
			if rev != nil {
				t.Fatalf("expected nil revision, got %+v", rev)
			}
			if !domerr.IsCode(err, domerr.CodeAborted) || domerr.ReasonOf(err) != domerr.ReasonStaleVersion {
				t.Fatalf("expected Aborted/STALE_VERSION, got %v", err)
			}
		})
	}
}

func TestResolveValidationAndPolicyErrors(t *testing.T) {
	ctx := context.Background()
	repo := newFakeRepo()
	catalog := newFakeCatalog("model-a")
	s, err := svc.New(repo, catalog)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := s.Create(ctx, svc.CreateInput{AgentID: "alpha", Config: baseConfig("model-a")}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := s.Publish(ctx, svc.VersionInput{AgentID: "alpha", Version: 1}); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	if _, err := s.SelectConfig(ctx, svc.SelectInput{System: "prod", AgentID: "alpha", Version: 1}); err != nil {
		t.Fatalf("SelectConfig: %v", err)
	}

	// Selector validation edge cases
	if _, err := s.Resolve(ctx, svc.ResolveInput{}); !domerr.IsCode(err, domerr.CodeInvalidArgument) {
		t.Fatalf("missing selector expected InvalidArgument, got %v", err)
	}
	if _, err := s.Resolve(ctx, svc.ResolveInput{Selector: svc.SelectorAgentID, AgentID: ""}); domerr.ReasonOf(err) != domerr.ReasonInvalidAgentID {
		t.Fatalf("empty agent_id selector expected INVALID_AGENT_ID, got %v", err)
	}
	if _, err := s.Resolve(ctx, svc.ResolveInput{Selector: svc.SelectorSystem, System: ""}); domerr.ReasonOf(err) != domerr.ReasonInvalidSystemName {
		t.Fatalf("empty system selector expected INVALID_SYSTEM_NAME, got %v", err)
	}
	if _, err := s.Resolve(ctx, svc.ResolveInput{Selector: svc.SelectorSystem, System: "prod", Version: 1}); !domerr.IsCode(err, domerr.CodeInvalidArgument) {
		t.Fatalf("system + version expected InvalidArgument, got %v", err)
	}

	// Remove model from catalog after publishing -> CodeFailedPrecondition on Resolve
	catalog.Set("model-other")
	for _, in := range []svc.ResolveInput{
		{Selector: svc.SelectorAgentID, AgentID: "alpha", Version: 1},
		{Selector: svc.SelectorSystem, System: "prod"},
	} {
		rev, err := s.Resolve(ctx, in)
		if rev != nil {
			t.Fatalf("expected nil rev on policy failure, got %+v", rev)
		}
		if !domerr.IsCode(err, domerr.CodeFailedPrecondition) {
			t.Fatalf("expected FailedPrecondition for %+v, got %v", in, err)
		}
	}
}

func TestDraftVersionOverflow(t *testing.T) {
	ctx := context.Background()
	repo := newFakeRepo()
	catalog := newFakeCatalog("model-a")
	s, err := svc.New(repo, catalog)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// Seed head at MaxVersion directly in fakeRepo.
	repo.mu.Lock()
	repo.state.heads["alpha"] = agent.MaxVersion
	repo.state.revisions["alpha"] = map[uint32]*agent.Revision{
		agent.MaxVersion: {
			AgentID: "alpha",
			Version: agent.MaxVersion,
			Status:  agent.StatusDraft,
			Config:  agent.Normalize(baseConfig("model-a")),
		},
	}
	repo.mu.Unlock()

	rev, err := s.Draft(ctx, svc.DraftInput{AgentID: "alpha", ExpectedVersion: agent.MaxVersion, Config: baseConfig("model-a")})
	if rev != nil {
		t.Fatalf("expected nil rev on overflow, got %+v", rev)
	}
	if !domerr.IsCode(err, domerr.CodeResourceExhausted) || domerr.ReasonOf(err) != domerr.ReasonVersionLimit {
		t.Fatalf("expected ResourceExhausted/VERSION_LIMIT, got %v", err)
	}
}

func TestCreateFailsFastBeforeTxOnInvalidConfig(t *testing.T) {
	ctx := context.Background()
	repo := newFakeRepo()
	repo.txErr = errors.New("tx should not be entered")
	catalog := newFakeCatalog("model-a")
	s, err := svc.New(repo, catalog)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := s.Create(ctx, svc.CreateInput{AgentID: "alpha", Config: baseConfig("disallowed-model")}); !domerr.IsCode(err, domerr.CodeInvalidArgument) {
		t.Fatalf("expected InvalidArgument before tx, got %v", err)
	}
	if _, err := s.Create(ctx, svc.CreateInput{AgentID: "BAD_ID", Config: baseConfig("model-a")}); domerr.ReasonOf(err) != domerr.ReasonInvalidAgentID {
		t.Fatalf("expected INVALID_AGENT_ID before tx, got %v", err)
	}
}

func TestConcurrentDraftsStrictlyOneSucceeds(t *testing.T) {
	ctx := context.Background()
	repo := newFakeRepo()
	catalog := newFakeCatalog("model-a")
	s, err := svc.New(repo, catalog)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := s.Create(ctx, svc.CreateInput{AgentID: "race", Config: baseConfig("model-a")}); err != nil {
		t.Fatalf("Create: %v", err)
	}

	const n = 16
	start := make(chan struct{})
	var (
		wg        sync.WaitGroup
		succeeded atomic.Int32
		aborted   atomic.Int32
		otherErr  atomic.Int32
	)
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := s.Draft(ctx, svc.DraftInput{AgentID: "race", ExpectedVersion: 1, Config: baseConfig("model-a")})
			switch {
			case err == nil:
				succeeded.Add(1)
			case domerr.IsCode(err, domerr.CodeAborted):
				aborted.Add(1)
			default:
				otherErr.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()

	if succeeded.Load() != 1 || aborted.Load() != n-1 || otherErr.Load() != 0 {
		t.Fatalf("race results: succeeded=%d aborted=%d other=%d (want 1, %d, 0)",
			succeeded.Load(), aborted.Load(), otherErr.Load(), n-1)
	}
}

func TestReadyAndSafeErrorLogging(t *testing.T) {
	ctx := context.Background()
	repo := newFakeRepo()
	catalog := newFakeCatalog("model-a")
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))
	s, err := svc.New(repo, catalog, svc.WithLogger(logger))
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if err := s.Ready(ctx); err != nil {
		t.Fatalf("Ready expected nil, got %v", err)
	}

	pingErr := domerr.Unavailable(domerr.ReasonStorageUnavailable, "Registry storage unavailable")
	repo.pingErr = pingErr
	if err := s.Ready(ctx); !errors.Is(err, pingErr) {
		t.Fatalf("Ready expected %v, got %v", pingErr, err)
	}

	// Ensure unexpected tx error is logged without leaking prompt text.
	const secretPrompt = "SUPER_SECRET_SYSTEM_PROMPT_DO_NOT_LOG"
	repo.txErr = domerr.Unavailable(domerr.ReasonStorageUnavailable, "Registry storage unavailable")
	cfg := baseConfig("model-a")
	cfg.SystemPrompt = secretPrompt
	if rev, err := s.Create(ctx, svc.CreateInput{AgentID: "alpha", Config: cfg}); rev != nil || !domerr.IsCode(err, domerr.CodeUnavailable) {
		t.Fatalf("Create expected Unavailable, got (%+v, %v)", rev, err)
	}
	logs := logBuf.String()
	if !strings.Contains(logs, "registry operation failed") {
		t.Fatalf("expected error log entry, got %q", logs)
	}
	if strings.Contains(logs, secretPrompt) {
		t.Fatalf("log leaked SystemPrompt contents: %q", logs)
	}
}
