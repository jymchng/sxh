package sqlite

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strconv"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

var versionRe = regexp.MustCompile(`^(\d+)_.*\.sql$`)

type migration struct {
	version int
	name    string
	body    string
}

func loadMigrations() ([]migration, error) {
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		return nil, fmt.Errorf("sqlite: read migrations: %w", err)
	}
	var out []migration
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		m := versionRe.FindStringSubmatch(e.Name())
		if m == nil {
			return nil, fmt.Errorf("sqlite: migration file %s does not match NNNN_name.sql", e.Name())
		}
		v, err := strconv.Atoi(m[1])
		if err != nil {
			return nil, fmt.Errorf("sqlite: migration version in %s: %w", e.Name(), err)
		}
		body, err := fs.ReadFile(migrationsFS, "migrations/"+e.Name())
		if err != nil {
			return nil, fmt.Errorf("sqlite: read %s: %w", e.Name(), err)
		}
		out = append(out, migration{version: v, name: e.Name(), body: string(body)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	return out, nil
}

// Migrate applies every embedded migration whose version is not yet
// recorded in schema_migrations, in ascending version order, one
// transaction each. It is idempotent and safe to run on every start. It
// returns the number of migrations applied.
//
// Set semantics (not "greater than MAX(version)") let parallel branches
// land migrations with pre-assigned numbers in any merge order: a lower
// number merged after a higher one was applied is still applied. Each
// migration must therefore be independent of later-numbered ones.
func Migrate(ctx context.Context, db *DB) (int, error) {
	return migrateWith(ctx, db, nil)
}

// migrateWith is Migrate over an explicit migration set (nil = embedded).
func migrateWith(ctx context.Context, db *DB, migrations []migration) (int, error) {
	if migrations == nil {
		var err error
		if migrations, err = loadMigrations(); err != nil {
			return 0, err
		}
	}
	seen := map[int]string{}
	for _, m := range migrations {
		if prev, dup := seen[m.version]; dup {
			return 0, fmt.Errorf("sqlite: duplicate migration version %d (%s, %s)", m.version, prev, m.name)
		}
		seen[m.version] = m.name
	}
	if err := db.WithTx(ctx, func(tx *Tx) error {
		_, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
			version    INTEGER PRIMARY KEY,
			name       TEXT NOT NULL,
			applied_at INTEGER NOT NULL
		)`)
		return err
	}); err != nil {
		return 0, fmt.Errorf("sqlite: ensure schema_migrations: %w", err)
	}

	done := map[int]bool{}
	if err := db.WithTx(ctx, func(tx *Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT version FROM schema_migrations`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var v int
			if err := rows.Scan(&v); err != nil {
				return err
			}
			done[v] = true
		}
		return rows.Err()
	}); err != nil {
		return 0, fmt.Errorf("sqlite: read applied migrations: %w", err)
	}

	applied := 0
	for _, m := range migrations {
		if done[m.version] {
			continue
		}
		err := db.WithTx(ctx, func(tx *Tx) error {
			if _, err := tx.ExecContext(ctx, m.body); err != nil {
				return fmt.Errorf("apply %s: %w", m.name, err)
			}
			_, err := tx.ExecContext(ctx,
				`INSERT INTO schema_migrations(version, name, applied_at) VALUES(?, ?, ?)`,
				m.version, m.name, nano(now()))
			return err
		})
		if err != nil {
			return applied, fmt.Errorf("sqlite: migration %s: %w", m.name, err)
		}
		applied++
	}
	return applied, nil
}

// SchemaVersion returns the current applied schema version.
func SchemaVersion(ctx context.Context, db *DB) (int, error) {
	var v int
	err := db.WithTx(ctx, func(tx *Tx) error {
		return tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&v)
	})
	return v, err
}
