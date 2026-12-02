package sqlite

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"testing"
	"time"
)

func openEmptyDB(t *testing.T) *DB {
	t.Helper()
	var b [6]byte
	_, _ = rand.Read(b[:])
	db, err := Open(context.Background(), fmt.Sprintf("file:sxh_mig_%s?mode=memory&cache=shared", hex.EncodeToString(b[:])), time.Second, 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func appliedVersions(t *testing.T, db *DB) []int {
	t.Helper()
	rows, err := db.SQL().Query(`SELECT version FROM schema_migrations ORDER BY version`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []int
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		out = append(out, v)
	}
	return out
}

// TestMigrateAppliesMissingLowerVersions pins the set semantics: a lower
// migration number merged after a higher one was already applied must
// still be applied (parallel workstreams land pre-assigned numbers in any
// order).
func TestMigrateAppliesMissingLowerVersions(t *testing.T) {
	ctx := context.Background()
	db := openEmptyDB(t)
	m1 := migration{version: 1, name: "0001_a.sql", body: `CREATE TABLE a (id INTEGER);`}
	m3 := migration{version: 3, name: "0003_c.sql", body: `CREATE TABLE c (id INTEGER);`}
	m2 := migration{version: 2, name: "0002_b.sql", body: `CREATE TABLE b (id INTEGER);`}

	if n, err := migrateWith(ctx, db, []migration{m1, m3}); err != nil || n != 2 {
		t.Fatalf("first run = %d, %v", n, err)
	}
	// Branch with 0002 merges later: 0002 is still applied, 0001/0003 not re-run.
	if n, err := migrateWith(ctx, db, []migration{m1, m2, m3}); err != nil || n != 1 {
		t.Fatalf("second run = %d, %v", n, err)
	}
	if got := appliedVersions(t, db); fmt.Sprint(got) != "[1 2 3]" {
		t.Fatalf("applied = %v", got)
	}
	if _, err := db.SQL().Exec(`INSERT INTO b(id) VALUES (1)`); err != nil {
		t.Fatalf("table from late migration missing: %v", err)
	}
	if n, err := migrateWith(ctx, db, []migration{m1, m2, m3}); err != nil || n != 0 {
		t.Fatalf("idempotent run = %d, %v", n, err)
	}
}

func TestMigrateRejectsDuplicateVersions(t *testing.T) {
	db := openEmptyDB(t)
	_, err := migrateWith(context.Background(), db, []migration{
		{version: 7, name: "0007_x.sql", body: `SELECT 1;`},
		{version: 7, name: "0007_y.sql", body: `SELECT 1;`},
	})
	if err == nil {
		t.Fatal("duplicate migration versions must be rejected")
	}
}

func TestMigrateFailureIsAtomicPerMigration(t *testing.T) {
	ctx := context.Background()
	db := openEmptyDB(t)
	_, err := migrateWith(ctx, db, []migration{
		{version: 1, name: "0001_ok.sql", body: `CREATE TABLE ok1 (id INTEGER);`},
		{version: 2, name: "0002_bad.sql", body: `CREATE TABLE bad (id INTEGER); THIS IS NOT SQL;`},
	})
	if err == nil {
		t.Fatal("broken migration must fail")
	}
	if got := appliedVersions(t, db); fmt.Sprint(got) != "[1]" {
		t.Fatalf("applied = %v", got)
	}
	if _, err := db.SQL().Exec(`INSERT INTO bad(id) VALUES (1)`); err == nil {
		t.Fatal("failed migration must roll back its statements")
	}
}

// TestEmbeddedMigrationsWellFormed guards the reserved numbering scheme.
func TestEmbeddedMigrationsWellFormed(t *testing.T) {
	all, err := loadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[int]bool{}
	for _, m := range all {
		if seen[m.version] {
			t.Fatalf("duplicate embedded version %d", m.version)
		}
		seen[m.version] = true
	}
	if !seen[1] || !seen[2] {
		t.Fatalf("expected 0001 and 0002 to be embedded: %v", seen)
	}
}
