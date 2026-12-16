// Command explain prints SQLite's EXPLAIN QUERY PLAN for the daemon's hot
// queries (OWN-070, docs/perf/research/daemon.md) against a daemon
// database, and the row counts of the tables they read.
//
//	go run ./scripts/perf/explain /path/to/sxh.db
package main

import (
	"database/sql"
	"fmt"
	"os"

	_ "modernc.org/sqlite"
)

// hot lists the statements a turn runs most often (daemonload SQL
// counters), with representative arguments.
var hot = []struct {
	name, q string
	args    []any
}{
	{"session get", `SELECT id, config FROM sessions WHERE id = ?`, []any{"x"}},
	{"visible history", `SELECT id, session_id, turn_id, type, content, seq, created_at, rewound_at, rewind_id FROM conversation_items WHERE session_id=? AND seq>? AND rewound_at IS NULL ORDER BY seq`, []any{"x", 0}},
	{"outbox discover", `SELECT o.session_id, MAX(e.sequence) FROM outbox o JOIN events e ON e.id = o.event_id WHERE o.status='pending' AND o.next_attempt_at <= ? GROUP BY o.session_id`, []any{int64(1) << 62}},
	{"latest event", `SELECT COALESCE(MAX(sequence), 0) FROM events WHERE session_id=?`, []any{"x"}},
	{"home fact events", `SELECT sequence, type, occurred_at, payload FROM events WHERE session_id=? AND sequence>? AND sequence<=? AND type IN (?,?,?,?,?) ORDER BY sequence`, []any{"x", 0, 1 << 30, "a", "b", "c", "d", "e"}},
	{"home file history", `SELECT f.id, f.path, f.sha256, f.created_at FROM file_snapshots f WHERE f.session_id=? AND f.sha256<>'' AND f.skipped='' AND f.existed=1 AND NOT EXISTS (SELECT 1 FROM home_file_versions h WHERE h.snapshot_id=f.id) ORDER BY f.item_seq, f.created_at`, []any{"x"}},
	{"tasks reminder", `SELECT type, content FROM conversation_items WHERE session_id = ? ORDER BY seq DESC LIMIT 2000`, []any{"x"}},
	{"latest compaction", `SELECT id FROM conversation_items WHERE session_id=? AND type=? ORDER BY seq DESC LIMIT 1`, []any{"x", "compaction"}},
	{"usage sum", `SELECT COALESCE(SUM(input_tokens+output_tokens),0) FROM usage_records WHERE session_id=?`, []any{"x"}},
	{"trust", `SELECT path, trusted, decided_by, decided_at FROM workspace_trust WHERE path=?`, []any{"/x"}},
	{"sequence", `SELECT last FROM sequences WHERE scope=?`, []any{"evt:x"}},
	{"outbox mark", `UPDATE outbox SET status='delivered', delivered_at=?, attempts=attempts+1 WHERE event_id=? AND status IN ('pending','delivering')`, []any{0, "x"}},
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: explain <sxh.db>")
		os.Exit(2)
	}
	db, err := sql.Open("sqlite", "file:"+os.Args[1]+"?mode=ro")
	if err != nil {
		panic(err)
	}
	defer db.Close()
	for _, t := range []string{"sessions", "conversation_items", "events", "outbox", "file_snapshots", "usage_records", "checkpoints", "home_transcripts"} {
		var n int64
		_ = db.QueryRow(`SELECT COUNT(*) FROM ` + t).Scan(&n)
		fmt.Printf("rows %-20s %d\n", t, n)
	}
	for _, h := range hot {
		fmt.Printf("\n== %s\n", h.name)
		rows, err := db.Query(`EXPLAIN QUERY PLAN `+h.q, h.args...)
		if err != nil {
			fmt.Println("  error:", err)
			continue
		}
		for rows.Next() {
			var id, parent, notused int
			var detail string
			if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
				fmt.Println("  scan:", err)
				break
			}
			fmt.Printf("  %d<-%d %s\n", id, parent, detail)
		}
		rows.Close()
	}
}
