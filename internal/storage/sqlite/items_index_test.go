package sqlite

import (
	"context"
	"strings"
	"testing"
)

// PERF-DMN-06: migration 0056 indexes conversation_items by (session_id,
// type, seq) and events by (session_id, type, sequence), and the lookups
// by type use them, in order, instead of walking and sorting the
// session's rows.
func TestItemsTypeIndex(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	for q, args := range map[string][]any{
		`SELECT id, created_at FROM conversation_items WHERE session_id=? AND type=? ORDER BY seq DESC LIMIT 1`:              {"s", "compaction"},
		`SELECT id FROM conversation_items WHERE session_id=? AND type IN (?) AND seq>? AND rewound_at IS NULL ORDER BY seq`: {"s", "compaction", 0},
		`SELECT sequence, payload FROM events WHERE session_id=? AND type=? ORDER BY sequence DESC LIMIT ?`:                  {"s", "usage.recorded", 20},
	} {
		rows, err := db.SQL().QueryContext(ctx, `EXPLAIN QUERY PLAN `+q, args...)
		if err != nil {
			t.Fatal(err)
		}
		var plan []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, detail)
		}
		_ = rows.Close()
		joined := strings.Join(plan, "\n")
		if !strings.Contains(joined, "_session_type_seq") || strings.Contains(joined, "TEMP B-TREE") {
			t.Fatalf("%s\nplan: %v", q, plan)
		}
	}
}
