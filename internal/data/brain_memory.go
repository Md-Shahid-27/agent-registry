package data

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/Md-Shahid-27/agent-registry/internal/biz"
	"github.com/google/uuid"
)

// MemoryBrainRepo provides a thread-safe in-memory biz.BrainRepo so
// storage.driver=memory exposes the same BrainService contract as Postgres.
type MemoryBrainRepo struct {
	mu     sync.RWMutex
	brains map[string]*biz.Brain
	audit  []AuditRow
}

// NewMemoryBrainRepo constructs an empty MemoryBrainRepo.
func NewMemoryBrainRepo() *MemoryBrainRepo {
	return &MemoryBrainRepo{
		brains: make(map[string]*biz.Brain),
	}
}

func (r *MemoryBrainRepo) Create(ctx context.Context, b *biz.Brain, actor string) (*biz.Brain, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.activeNameExists(b.Name, "") {
		return nil, fmt.Errorf("%w: brain name already exists", biz.ErrBrainConflict)
	}

	now := time.Now().UTC()
	cp := *b
	cp.ID = uuid.NewString()
	cp.Discarded = biz.DiscardedNo
	cp.CreatedAt = now
	cp.UpdatedAt = now
	r.brains[cp.ID] = &cp
	r.recordAudit("brain", cp.ID, "create", actor, now)
	return cloneBrain(&cp), nil
}

func (r *MemoryBrainRepo) Put(ctx context.Context, b *biz.Brain, actor string) (*biz.Brain, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	existing, ok := r.brains[b.ID]
	if !ok || existing.Discarded != biz.DiscardedNo {
		return nil, biz.ErrBrainNotFound
	}
	if r.activeNameExists(b.Name, b.ID) {
		return nil, fmt.Errorf("%w: brain name already exists", biz.ErrBrainConflict)
	}

	now := time.Now().UTC()
	existing.Name = b.Name
	existing.Provider = b.Provider
	existing.ModelName = b.ModelName
	existing.CurlTemplate = b.CurlTemplate
	existing.EndpointURL = b.EndpointURL
	existing.HTTPMethod = b.HTTPMethod
	existing.HeadersJSON = b.HeadersJSON
	existing.AuthKeyRef = b.AuthKeyRef
	existing.DefaultParams = b.DefaultParams
	existing.TimeoutSeconds = b.TimeoutSeconds
	existing.UpdatedAt = now
	r.recordAudit("brain", existing.ID, "put", actor, now)
	return cloneBrain(existing), nil
}

func (r *MemoryBrainRepo) Patch(ctx context.Context, id string, updates map[string]any, actor string) (*biz.Brain, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	existing, ok := r.brains[id]
	if !ok || existing.Discarded != biz.DiscardedNo {
		return nil, biz.ErrBrainNotFound
	}
	if name, ok := updates["name"].(string); ok && r.activeNameExists(name, id) {
		return nil, fmt.Errorf("%w: brain name already exists", biz.ErrBrainConflict)
	}

	for k, v := range updates {
		switch k {
		case "name":
			existing.Name = v.(string)
		case "provider":
			existing.Provider = v.(string)
		case "model_name":
			existing.ModelName = v.(string)
		case "curl_template":
			existing.CurlTemplate = v.(string)
		case "endpoint_url":
			existing.EndpointURL = v.(string)
		case "http_method":
			existing.HTTPMethod = v.(string)
		case "headers_json":
			existing.HeadersJSON = v.(string)
		case "auth_key_ref":
			existing.AuthKeyRef = v.(string)
		case "default_params":
			existing.DefaultParams = v.(string)
		case "timeout_seconds":
			existing.TimeoutSeconds = v.(int32)
		}
	}
	now := time.Now().UTC()
	existing.UpdatedAt = now
	r.recordAudit("brain", existing.ID, "patch", actor, now)
	return cloneBrain(existing), nil
}

func (r *MemoryBrainRepo) Get(ctx context.Context, id string) (*biz.Brain, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	existing, ok := r.brains[id]
	if !ok || existing.Discarded != biz.DiscardedNo {
		return nil, biz.ErrBrainNotFound
	}
	return cloneBrain(existing), nil
}

func (r *MemoryBrainRepo) List(ctx context.Context, limit int, offset int) ([]*biz.Brain, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	active := make([]*biz.Brain, 0, len(r.brains))
	for _, b := range r.brains {
		if b.Discarded == biz.DiscardedNo {
			active = append(active, b)
		}
	}
	sort.Slice(active, func(i, j int) bool {
		if active[i].CreatedAt.Equal(active[j].CreatedAt) {
			return active[i].ID > active[j].ID
		}
		return active[i].CreatedAt.After(active[j].CreatedAt)
	})
	if offset >= len(active) {
		return []*biz.Brain{}, nil
	}
	end := offset + limit
	if end > len(active) {
		end = len(active)
	}
	out := make([]*biz.Brain, 0, end-offset)
	for _, b := range active[offset:end] {
		out = append(out, cloneBrain(b))
	}
	return out, nil
}

func (r *MemoryBrainRepo) Discard(ctx context.Context, id string, actor string) (*biz.Brain, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	existing, ok := r.brains[id]
	if !ok || existing.Discarded != biz.DiscardedNo {
		return nil, biz.ErrBrainNotFound
	}
	now := time.Now().UTC()
	existing.Discarded = biz.DiscardedYes
	existing.UpdatedAt = now
	r.recordAudit("brain", existing.ID, "discard", actor, now)
	return cloneBrain(existing), nil
}

func (r *MemoryBrainRepo) activeNameExists(name string, excludeID string) bool {
	for _, b := range r.brains {
		if b.Discarded == biz.DiscardedNo && b.Name == name && b.ID != excludeID {
			return true
		}
	}
	return false
}

func (r *MemoryBrainRepo) recordAudit(entityType string, entityID string, action string, actor string, now time.Time) {
	r.audit = append(r.audit, AuditRow{
		ID:         int64(len(r.audit)) + 1,
		EntityType: entityType,
		EntityID:   entityID,
		Action:     action,
		Actor:      actor,
		CreatedAt:  now,
	})
}

func cloneBrain(b *biz.Brain) *biz.Brain {
	if b == nil {
		return nil
	}
	cp := *b
	return &cp
}
