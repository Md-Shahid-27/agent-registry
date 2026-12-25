package repository

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/Md-Shahid-27/agent-registry/internal/domain/agent"
	domerr "github.com/Md-Shahid-27/agent-registry/internal/domain/errors"
	domreg "github.com/Md-Shahid-27/agent-registry/internal/domain/registry"
)

var (
	_ domreg.Repository = (*MemoryRepository)(nil)
	_ domreg.Tx         = (*memoryTx)(nil)
)

type revisionKey struct {
	agentID string
	version uint32
}

type pinTarget struct {
	agentID string
	version uint32
}

// MemoryRepository is a thread-safe in-memory implementation of domreg.Repository
// with atomic transaction commit/rollback semantics matching PostgreSQL.
type MemoryRepository struct {
	mu         sync.RWMutex
	heads      map[string]uint32
	revisions  map[revisionKey]*agent.Revision
	selections map[string]pinTarget
	pingErr    atomic.Pointer[error]
	archived   map[string]bool
	audit      []domreg.AuditEvent
}

// NewMemoryRepository returns an empty MemoryRepository ready for concurrent use.
func NewMemoryRepository() *MemoryRepository {
	return &MemoryRepository{
		archived:   make(map[string]bool),
		heads:      make(map[string]uint32),
		revisions:  make(map[revisionKey]*agent.Revision),
		selections: make(map[string]pinTarget),
	}
}

// SetPingError overrides the error returned by Ping (useful for readiness tests).
// Passing nil clears the injected error.
func (r *MemoryRepository) SetPingError(err error) {
	if err == nil {
		r.pingErr.Store(nil)
		return
	}
	r.pingErr.Store(&err)
}

// WithinTx executes fn under an exclusive lock using a staged write overlay.
// Changes are committed only if fn returns nil.
func (r *MemoryRepository) WithinTx(ctx context.Context, fn func(ctx context.Context, tx domreg.Tx) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return err
	}
	tx := &memoryTx{
		repo:       r,
		heads:      make(map[string]uint32),
		revisions:  make(map[revisionKey]*agent.Revision),
		selections: make(map[string]pinTarget),
	}
	if err := fn(ctx, tx); err != nil {
		return err
	}
	tx.commit()
	return nil
}

func (r *MemoryRepository) GetRevision(ctx context.Context, agentID string, version uint32) (*agent.Revision, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	return r.findRevisionLocked(agentID, version, false, nil)
}

func (r *MemoryRepository) GetPublished(ctx context.Context, agentID string, version uint32) (*agent.Revision, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	return r.findRevisionLocked(agentID, version, true, nil)
}

func (r *MemoryRepository) ResolveSystem(ctx context.Context, system string) (*agent.Revision, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	return r.resolveSystemLocked(system, nil)
}

func (r *MemoryRepository) ListAgents(ctx context.Context, afterID string, limit uint32) ([]*agent.Revision, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	if limit == 0 {
		return nil, nil
	}
	ids := make([]string, 0, len(r.heads))
	for id := range r.heads {
		if id > afterID && !r.archived[id] {
			ids = append(ids, id)
		}
	}
	// Go string comparison matches PostgreSQL COLLATE "C" byte ordering.
	slices.Sort(ids)

	maxItems := int(limit)
	if len(ids) < maxItems {
		maxItems = len(ids)
	}
	out := make([]*agent.Revision, 0, maxItems)
	for _, id := range ids {
		if len(out) >= maxItems {
			break
		}
		head := r.heads[id]
		if rev, ok := r.revisions[revisionKey{agentID: id, version: head}]; ok {
			out = append(out, rev.Clone())
		}
	}
	return out, nil
}

func (r *MemoryRepository) ListVersions(ctx context.Context, agentID string, beforeVersion uint32, limit uint32) ([]*agent.Revision, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	if limit == 0 {
		return nil, nil
	}
	var matches []*agent.Revision
	for key, rev := range r.revisions {
		if key.agentID != agentID {
			continue
		}
		if beforeVersion > 0 && key.version >= beforeVersion {
			continue
		}
		matches = append(matches, rev)
	}
	slices.SortFunc(matches, func(a, b *agent.Revision) int {
		return cmp.Compare(b.Version, a.Version)
	})
	if len(matches) > int(limit) {
		matches = matches[:int(limit)]
	}
	out := make([]*agent.Revision, len(matches))
	for i, rev := range matches {
		out[i] = rev.Clone()
	}
	return out, nil
}

func (r *MemoryRepository) Ping(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if ptr := r.pingErr.Load(); ptr != nil {
		return *ptr
	}
	return nil
}

func (r *MemoryRepository) lookupHeadLocked(agentID string, overlay map[string]uint32) (uint32, bool) {
	if overlay != nil {
		if v, ok := overlay[agentID]; ok {
			return v, true
		}
	}
	v, ok := r.heads[agentID]
	return v, ok
}

func (r *MemoryRepository) lookupRevisionLocked(key revisionKey, overlay map[revisionKey]*agent.Revision) (*agent.Revision, bool) {
	if overlay != nil {
		if rev, ok := overlay[key]; ok {
			return rev, true
		}
	}
	rev, ok := r.revisions[key]
	return rev, ok
}

func (r *MemoryRepository) findRevisionLocked(agentID string, version uint32, publishedOnly bool, overlay map[revisionKey]*agent.Revision) (*agent.Revision, error) {
	if publishedOnly && r.archived[agentID] {
		return nil, domerr.NotFound(domerr.ReasonNotFound, "Configuration not found")
	}
	if version > 0 {
		rev, ok := r.lookupRevisionLocked(revisionKey{agentID: agentID, version: version}, overlay)
		if !ok || (publishedOnly && rev.Status != agent.StatusPublished) {
			return nil, domerr.NotFound(domerr.ReasonNotFound, "Configuration not found")
		}
		return rev.Clone(), nil
	}

	var best *agent.Revision
	consider := func(rev *agent.Revision) {
		if rev.AgentID != agentID {
			return
		}
		if publishedOnly && rev.Status != agent.StatusPublished {
			return
		}
		if best == nil || rev.Version > best.Version {
			best = rev
		}
	}
	for key, rev := range r.revisions {
		if key.agentID != agentID {
			continue
		}
		if overlay != nil {
			if ov, ok := overlay[key]; ok {
				consider(ov)
				continue
			}
		}
		consider(rev)
	}
	for key, rev := range overlay {
		if key.agentID == agentID {
			consider(rev)
		}
	}
	if best == nil {
		return nil, domerr.NotFound(domerr.ReasonNotFound, "Configuration not found")
	}
	return best.Clone(), nil
}

func (r *MemoryRepository) resolveSystemLocked(system string, tx *memoryTx) (*agent.Revision, error) {
	var (
		target pinTarget
		ok     bool
	)
	if tx != nil {
		target, ok = tx.selections[system]
	}
	if !ok {
		target, ok = r.selections[system]
	}
	if !ok {
		return nil, domerr.NotFound(domerr.ReasonNotFound, "Configuration not found")
	}
	var revOverlay map[revisionKey]*agent.Revision
	if tx != nil {
		revOverlay = tx.revisions
	}
	rev, ok := r.lookupRevisionLocked(revisionKey(target), revOverlay)
	if !ok || r.archived[target.agentID] || rev.Status != agent.StatusPublished {
		return nil, domerr.NotFound(domerr.ReasonNotFound, "Configuration not found")
	}
	return rev.Clone(), nil
}

type memoryTx struct {
	events     []domreg.AuditEvent
	repo       *MemoryRepository
	heads      map[string]uint32
	revisions  map[revisionKey]*agent.Revision
	selections map[string]pinTarget
}

func (tx *memoryTx) commit() {
	for _, event := range tx.events {
		tx.repo.record(event)
	}
	for id, v := range tx.heads {
		tx.repo.heads[id] = v
	}
	for key, rev := range tx.revisions {
		tx.repo.revisions[key] = rev
	}
	for sys, target := range tx.selections {
		tx.repo.selections[sys] = target
	}
}

func (tx *memoryTx) CreateHead(ctx context.Context, agentID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, exists := tx.repo.lookupHeadLocked(agentID, tx.heads); exists {
		return domerr.AlreadyExists(domerr.ReasonAgentExists, "Agent already exists")
	}
	tx.heads[agentID] = 1
	return nil
}

func (tx *memoryTx) LockHead(ctx context.Context, agentID string) (uint32, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	v, ok := tx.repo.lookupHeadLocked(agentID, tx.heads)
	if !ok || tx.repo.archived[agentID] {
		return 0, domerr.NotFound(domerr.ReasonAgentNotFound, "Agent not found")
	}
	return v, nil
}

func (tx *memoryTx) AdvanceHead(ctx context.Context, agentID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	v, ok := tx.repo.lookupHeadLocked(agentID, tx.heads)
	if !ok || tx.repo.archived[agentID] {
		return domerr.NotFound(domerr.ReasonAgentNotFound, "Agent not found")
	}
	if v == agent.MaxVersion {
		return domerr.FailedPrecondition(domerr.ReasonVersionLimit, "Maximum version reached")
	}
	tx.heads[agentID] = v + 1
	return nil
}

func (tx *memoryTx) InsertDraft(ctx context.Context, agentID string, version uint32, cfg agent.Configuration) (*agent.Revision, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, ok := tx.repo.lookupHeadLocked(agentID, tx.heads); !ok {
		return nil, domerr.NotFound(domerr.ReasonAgentNotFound, "Agent not found")
	}
	key := revisionKey{agentID: agentID, version: version}
	if _, exists := tx.repo.lookupRevisionLocked(key, tx.revisions); exists {
		return nil, domerr.Aborted(domerr.ReasonStaleVersion, "Concurrent modification conflict")
	}
	rev := &agent.Revision{
		AgentID: agentID,
		Version: version,
		Status:  agent.StatusDraft,
		Config:  cfg.Clone(),
	}
	tx.revisions[key] = rev
	tx.events = append(tx.events, newAudit(ctx, agentID, version, draftAction(version), ""))
	return rev.Clone(), nil
}

func (tx *memoryTx) Publish(ctx context.Context, agentID string, version uint32) (*agent.Revision, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	key := revisionKey{agentID: agentID, version: version}
	existing, ok := tx.repo.lookupRevisionLocked(key, tx.revisions)
	if !ok {
		return nil, domerr.NotFound(domerr.ReasonNotFound, "Configuration not found")
	}
	updated := existing.Clone()
	updated.Status = agent.StatusPublished
	tx.revisions[key] = updated
	tx.events = append(tx.events, newAudit(ctx, agentID, version, "publish", ""))
	return updated.Clone(), nil
}

func (tx *memoryTx) FindRevision(ctx context.Context, agentID string, version uint32) (*agent.Revision, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return tx.repo.findRevisionLocked(agentID, version, false, tx.revisions)
}

func (tx *memoryTx) FindPublished(ctx context.Context, agentID string, version uint32) (*agent.Revision, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return tx.repo.findRevisionLocked(agentID, version, true, tx.revisions)
}

func (tx *memoryTx) Pin(ctx context.Context, system string, agentID string, version uint32) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	key := revisionKey{agentID: agentID, version: version}
	if _, ok := tx.repo.lookupRevisionLocked(key, tx.revisions); !ok || tx.repo.archived[agentID] {
		return domerr.NotFound(domerr.ReasonNotFound, "Configuration not found")
	}
	tx.events = append(tx.events, newAudit(ctx, agentID, version, "select", system))
	tx.selections[system] = pinTarget{agentID: agentID, version: version}
	return nil
}

func (tx *memoryTx) ResolveSystem(ctx context.Context, system string) (*agent.Revision, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return tx.repo.resolveSystemLocked(system, tx)
}
