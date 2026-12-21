package afterword

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const schemaSQL = `
CREATE TABLE IF NOT EXISTS books (
 database_id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 id TEXT NOT NULL, title TEXT NOT NULL, author TEXT NOT NULL DEFAULT '', year TEXT NOT NULL DEFAULT '',
 rating DOUBLE PRECISION NOT NULL, date_read TEXT NOT NULL DEFAULT '', physical BOOLEAN NOT NULL,
 tags TEXT[] NOT NULL DEFAULT ARRAY[]::TEXT[], review TEXT NOT NULL DEFAULT '', cover TEXT NOT NULL DEFAULT '',
 cover_data BYTEA, cover_content_type TEXT, created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
ALTER TABLE books ADD COLUMN IF NOT EXISTS manga BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE books ADD COLUMN IF NOT EXISTS cover_data BYTEA;
ALTER TABLE books ADD COLUMN IF NOT EXISTS cover_content_type TEXT;
CREATE TABLE IF NOT EXISTS games (
 database_id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 id TEXT NOT NULL, title TEXT NOT NULL, release_year TEXT NOT NULL DEFAULT '', link TEXT NOT NULL DEFAULT '', hours TEXT NOT NULL DEFAULT '',
 rating DOUBLE PRECISION NOT NULL, date_played TEXT NOT NULL DEFAULT '', owned BOOLEAN NOT NULL,
 review TEXT NOT NULL DEFAULT '', poster TEXT NOT NULL DEFAULT '', created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
ALTER TABLE games ADD COLUMN IF NOT EXISTS release_year TEXT NOT NULL DEFAULT '';
CREATE TABLE IF NOT EXISTS movies (
 database_id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 id TEXT NOT NULL, title TEXT NOT NULL, year TEXT NOT NULL DEFAULT '', rating DOUBLE PRECISION NOT NULL,
 date_watched TEXT NOT NULL DEFAULT '', cinema BOOLEAN NOT NULL, review TEXT NOT NULL DEFAULT '',
 poster TEXT NOT NULL DEFAULT '', created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE TABLE IF NOT EXISTS animes (
 database_id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 id TEXT NOT NULL, title TEXT NOT NULL, episodes TEXT NOT NULL DEFAULT '', rating DOUBLE PRECISION NOT NULL,
 date_watched TEXT NOT NULL DEFAULT '', anime_type TEXT NOT NULL DEFAULT '', manga BOOLEAN NOT NULL,
 review TEXT NOT NULL DEFAULT '', poster TEXT NOT NULL DEFAULT '', created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE TABLE IF NOT EXISTS app_secrets (
 name TEXT PRIMARY KEY, encrypted_value BYTEA NOT NULL, nonce BYTEA NOT NULL,
 authentication_tag BYTEA NOT NULL, updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE TABLE IF NOT EXISTS schema_migrations (
 version INTEGER PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE TABLE IF NOT EXISTS media_tracking (
 category TEXT NOT NULL CHECK (category IN ('books','movies','games','animes')),
 media_id TEXT NOT NULL,
 title TEXT,
 image TEXT,
 detail TEXT,
 status TEXT NOT NULL CHECK (status IN ('waitlist','in_progress','completed','dropped')),
 progress_current INTEGER, progress_total INTEGER,
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(), updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 started_at TIMESTAMPTZ, completed_at TIMESTAMPTZ,
 PRIMARY KEY (category, media_id),
 CHECK (progress_current IS NULL OR progress_current >= 0),
 CHECK (progress_total IS NULL OR progress_total > 0)
);
CREATE TABLE IF NOT EXISTS media_favorites (
 category TEXT NOT NULL CHECK (category IN ('books','movies','games','animes')),
 media_id TEXT NOT NULL,
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 PRIMARY KEY (category, media_id)
);
CREATE TABLE IF NOT EXISTS media_favorite_settings (
 category TEXT PRIMARY KEY CHECK (category IN ('books','movies','games','animes')),
 configured_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
ALTER TABLE media_tracking ADD COLUMN IF NOT EXISTS title TEXT;
ALTER TABLE media_tracking ADD COLUMN IF NOT EXISTS image TEXT;
ALTER TABLE media_tracking ADD COLUMN IF NOT EXISTS detail TEXT;
ALTER TABLE media_tracking ADD COLUMN IF NOT EXISTS manga BOOLEAN NOT NULL DEFAULT FALSE;
CREATE INDEX IF NOT EXISTS media_tracking_status_category_idx ON media_tracking(status, category);
INSERT INTO schema_migrations(version) VALUES (1) ON CONFLICT DO NOTHING;
INSERT INTO schema_migrations(version) VALUES (2) ON CONFLICT DO NOTHING;
INSERT INTO schema_migrations(version) VALUES (3) ON CONFLICT DO NOTHING;
INSERT INTO schema_migrations(version) VALUES (4) ON CONFLICT DO NOTHING;
INSERT INTO schema_migrations(version) VALUES (5) ON CONFLICT DO NOTHING;
INSERT INTO schema_migrations(version) VALUES (6) ON CONFLICT DO NOTHING;
`

func normalizeDatabaseURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "postgres://") || strings.HasPrefix(trimmed, "postgresql://") {
		u, err := url.Parse(trimmed)
		if err != nil {
			return "", fmt.Errorf("invalid NEON_CONNECTION_STRING: %w", err)
		}
		q := u.Query()
		if q.Get("sslmode") == "" {
			q.Set("sslmode", "require")
		}
		u.RawQuery = q.Encode()
		return u.String(), nil
	}
	return trimmed, nil
}

func openDatabase(ctx context.Context, rawURL string) (*pgxpool.Pool, error) {
	connectionString, err := normalizeDatabaseURL(rawURL)
	if err != nil {
		return nil, err
	}
	config, err := pgxpool.ParseConfig(connectionString)
	if err != nil {
		return nil, fmt.Errorf("invalid NEON_CONNECTION_STRING: %w", err)
	}
	config.MaxConns = 5
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("connect to PostgreSQL: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connect to PostgreSQL: %w", err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		pool.Close()
		return nil, fmt.Errorf("begin database migration: %w", err)
	}
	for _, statement := range strings.Split(schemaSQL, ";") {
		if strings.TrimSpace(statement) == "" {
			continue
		}
		if _, err := tx.Exec(ctx, statement); err != nil {
			_ = tx.Rollback(ctx)
			pool.Close()
			return nil, fmt.Errorf("initialize database schema: %w", err)
		}
	}
	rows, err := tx.Query(ctx, `SELECT conname FROM pg_constraint
WHERE conrelid='media_tracking'::regclass AND contype='c'
  AND pg_get_constraintdef(oid) ILIKE '%progress_current%progress_total%'
  AND pg_get_constraintdef(oid) LIKE '%<=%'`)
	if err != nil {
		_ = tx.Rollback(ctx)
		pool.Close()
		return nil, fmt.Errorf("remove progress upper bound: %w", err)
	}
	var constraints []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			_ = tx.Rollback(ctx)
			pool.Close()
			return nil, fmt.Errorf("read progress constraint: %w", err)
		}
		constraints = append(constraints, name)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		_ = tx.Rollback(ctx)
		pool.Close()
		return nil, fmt.Errorf("read progress constraints: %w", err)
	}
	rows.Close()
	for _, name := range constraints {
		if _, err := tx.Exec(ctx, "ALTER TABLE media_tracking DROP CONSTRAINT "+pgx.Identifier{name}.Sanitize()); err != nil {
			_ = tx.Rollback(ctx)
			pool.Close()
			return nil, fmt.Errorf("remove progress upper bound: %w", err)
		}
	}
	var statusConstraintReady bool
	err = tx.QueryRow(ctx, `SELECT EXISTS (
  SELECT 1 FROM pg_constraint
  WHERE conrelid='media_tracking'::regclass AND conname='media_tracking_status_check'
    AND pg_get_constraintdef(oid) ILIKE '%currently%'
)`).Scan(&statusConstraintReady)
	if err != nil {
		_ = tx.Rollback(ctx)
		pool.Close()
		return nil, fmt.Errorf("check tracking status constraint: %w", err)
	}
	if !statusConstraintReady {
		statusRows, err := tx.Query(ctx, `SELECT c.conname FROM pg_constraint c
WHERE c.conrelid='media_tracking'::regclass AND c.contype='c'
  AND EXISTS (
    SELECT 1 FROM unnest(c.conkey) AS key(attnum)
    JOIN pg_attribute a ON a.attrelid=c.conrelid AND a.attnum=key.attnum
    WHERE a.attname='status'
  )`)
		if err != nil {
			_ = tx.Rollback(ctx)
			pool.Close()
			return nil, fmt.Errorf("read tracking status constraints: %w", err)
		}
		var statusConstraints []string
		for statusRows.Next() {
			var name string
			if err := statusRows.Scan(&name); err != nil {
				statusRows.Close()
				_ = tx.Rollback(ctx)
				pool.Close()
				return nil, fmt.Errorf("read tracking status constraint: %w", err)
			}
			statusConstraints = append(statusConstraints, name)
		}
		if err := statusRows.Err(); err != nil {
			statusRows.Close()
			_ = tx.Rollback(ctx)
			pool.Close()
			return nil, fmt.Errorf("read tracking status constraints: %w", err)
		}
		statusRows.Close()
		for _, name := range statusConstraints {
			if _, err := tx.Exec(ctx, "ALTER TABLE media_tracking DROP CONSTRAINT "+pgx.Identifier{name}.Sanitize()); err != nil {
				_ = tx.Rollback(ctx)
				pool.Close()
				return nil, fmt.Errorf("update tracking status constraint: %w", err)
			}
		}
		if _, err := tx.Exec(ctx, `ALTER TABLE media_tracking ADD CONSTRAINT media_tracking_status_check
CHECK (status IN ('waitlist','in_progress','currently','completed','dropped'))`); err != nil {
			_ = tx.Rollback(ctx)
			pool.Close()
			return nil, fmt.Errorf("allow currently tracking status: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("finish database migration: %w", err)
	}
	return pool, nil
}
