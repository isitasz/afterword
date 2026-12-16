-- Additive migration: creates personal tracking rows without modifying catalog records.
CREATE TABLE IF NOT EXISTS schema_migrations (
    version INTEGER PRIMARY KEY,
    applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS media_tracking (
    category TEXT NOT NULL CHECK (category IN ('books', 'movies', 'games', 'animes')),
    media_id TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('waitlist', 'in_progress', 'completed', 'dropped')),
    progress_current INTEGER,
    progress_total INTEGER,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    started_at TIMESTAMPTZ,
    completed_at TIMESTAMPTZ,
    PRIMARY KEY (category, media_id),
    CHECK (progress_current IS NULL OR progress_current >= 0),
    CHECK (progress_total IS NULL OR progress_total > 0),
    CHECK (progress_current IS NULL OR progress_total IS NULL OR progress_current <= progress_total)
);

CREATE INDEX IF NOT EXISTS media_tracking_status_category_idx
    ON media_tracking (status, category);

INSERT INTO schema_migrations (version) VALUES (1) ON CONFLICT DO NOTHING;
