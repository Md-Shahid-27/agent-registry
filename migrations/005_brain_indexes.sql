-- Speed up ListBrains (WHERE discarded = 'N' ORDER BY created_at DESC, id DESC).
CREATE INDEX IF NOT EXISTS idx_brains_created_active
    ON brains(created_at DESC, id DESC) WHERE discarded = 'N';
