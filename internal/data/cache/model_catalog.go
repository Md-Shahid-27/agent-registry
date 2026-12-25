// Package cache provides lock-free read-side caching helpers for the registry.
package cache

import (
	"slices"
	"strings"
	"sync/atomic"

	domreg "github.com/Md-Shahid-27/agent-registry/internal/domain/registry"
)

var _ domreg.ModelCatalog = (*ModelCatalog)(nil)

// ModelCatalog holds a sorted, deduplicated, immutable snapshot of allowed model IDs.
// Reads are lock-free; reloads atomically swap the snapshot.
type ModelCatalog struct {
	allowUnrestricted bool
	models            atomic.Pointer[[]string]
}

// NewModelCatalog constructs a ModelCatalog initialized from models.
func NewModelCatalog(models []string, allowUnrestricted bool) *ModelCatalog {
	c := &ModelCatalog{allowUnrestricted: allowUnrestricted}
	c.Reload(models)
	return c
}

// Reload normalizes models (trims, drops blanks, sorts, deduplicates) and
// atomically replaces the active catalog snapshot.
func (c *ModelCatalog) Reload(models []string) {
	norm := normalize(models)
	c.models.Store(&norm)
}

// ReloadCSV splits raw on commas, normalizes the resulting model IDs, and
// atomically replaces the active catalog snapshot.
func (c *ModelCatalog) ReloadCSV(raw string) {
	if strings.TrimSpace(raw) == "" {
		c.Reload(nil)
		return
	}
	c.Reload(strings.Split(raw, ","))
}

// List returns a sorted, deduplicated copy of allowed model identifiers.
// An empty slice indicates no explicit model IDs.
func (c *ModelCatalog) List() []string {
	snap := c.load()
	if len(snap) == 0 {
		return nil
	}
	out := make([]string, len(snap))
	copy(out, snap)
	return out
}

// Contains reports whether model is permitted by the catalog.
// Empty catalogs deny access unless explicitly configured otherwise.
func (c *ModelCatalog) Contains(model string) bool {
	snap := c.load()
	if len(snap) == 0 {
		return c.allowUnrestricted
	}
	_, ok := slices.BinarySearch(snap, model)
	return ok
}

func (c *ModelCatalog) load() []string {
	ptr := c.models.Load()
	if ptr == nil {
		return nil
	}
	return *ptr
}

func normalize(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		trimmed := strings.TrimSpace(item)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		return nil
	}
	slices.Sort(out)
	return slices.Compact(out)
}
