// Package migrations installs the embedded, ordered registry schema.
package migrations

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"fmt"
	"io/fs"

	"github.com/jackc/pgx/v5"
)

//go:embed *.sql
var scripts embed.FS

// Apply serializes deploys and rolls back the entire batch on failure.
func Apply(ctx context.Context, conn *pgx.Conn) error {
	return pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(178732281, 1)"); err != nil {
			return err
		}
		var schema string
		if err := tx.QueryRow(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "SET LOCAL search_path = "+pgx.Identifier{schema}.Sanitize()); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS registry_migrations (
    name text PRIMARY KEY, checksum bytea NOT NULL, applied_at timestamptz NOT NULL DEFAULT now()
  )`); err != nil {
			return err
		}
		names, err := fs.Glob(scripts, "*.sql")
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, "SELECT name, checksum FROM registry_migrations ORDER BY name COLLATE \"C\"")
		if err != nil {
			return err
		}
		type record struct {
			Name     string
			Checksum []byte
		}
		history, err := pgx.CollectRows(rows, pgx.RowToStructByPos[record])
		if err != nil {
			return err
		}
		if len(history) > len(names) {
			return fmt.Errorf("database has newer migrations")
		}
		for i, name := range names {
			sql, err := scripts.ReadFile(name)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(sql)
			if i < len(history) {
				if history[i].Name != name || !bytes.Equal(history[i].Checksum, sum[:]) {
					return fmt.Errorf("migration history mismatch at %s", name)
				}
				continue
			}
			if name == "001_registry.sql" {
				exists, err := legacySchema(ctx, tx)
				if err != nil {
					return err
				}
				if exists {
					sql = nil
				}
			}
			if len(sql) > 0 {
				if _, err := tx.Exec(ctx, string(sql)); err != nil {
					return fmt.Errorf("%s: %w", name, err)
				}
			}
			if _, err := tx.Exec(ctx, "INSERT INTO registry_migrations(name,checksum) VALUES($1,$2)", name, sum[:]); err != nil {
				return err
			}
		}
		return nil
	})
}

// Older installations applied 001 directly. Require the original layout
// before recording that baseline. Never drop or replace existing data.
func legacySchema(ctx context.Context, tx pgx.Tx) (bool, error) {
	var count int
	var valid bool
	err := tx.QueryRow(ctx, `
 WITH layouts AS (
  SELECT c.relname, string_agg(a.attname || ':' || a.atttypid::regtype::text, ',' ORDER BY a.attnum) AS cols,
         bool_and(a.attnotnull) AS required,
         (SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conrelid=c.oid AND contype='p') AS pk
  FROM pg_class c JOIN pg_attribute a ON a.attrelid=c.oid
  WHERE c.relnamespace=current_schema()::regnamespace AND c.relname IN ('agent_heads','revisions','selections')
    AND a.attnum>0 AND NOT a.attisdropped
  GROUP BY c.oid
 )
 SELECT count(*), count(*)=3 AND bool_and(required AND coalesce(CASE relname
  WHEN 'agent_heads' THEN cols='agent_id:text,latest_version:bigint' AND pk='PRIMARY KEY (agent_id)'
  WHEN 'revisions' THEN cols='agent_id:text,version:bigint,published:boolean,config:bytea' AND pk='PRIMARY KEY (agent_id, version)'
  WHEN 'selections' THEN cols='system:text,agent_id:text,version:bigint' AND pk='PRIMARY KEY (system)'
 END,false)) FROM layouts`).Scan(&count, &valid)
	if err != nil {
		return false, err
	}
	if count > 0 && !valid {
		return false, fmt.Errorf("incomplete or incompatible legacy registry schema")
	}
	return valid, nil
}
