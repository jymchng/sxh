package sqlite

import (
	"context"
	"strings"
	"testing"
)

// PERF-DMN-06: migration 0056 indexes conversation_items by (session_id,
// type, seq), and the lookups by item type use it instead of walking
// the session's items.
func TestItemsTypeIndex(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	for q, args := range map[string][]any{
		`SELECT id, created_at FROM conversation_items WHERE session_id=? AND type=? ORDER BY seq DESC LIMIT 1`:              {"s", "compaction"},
		`SELECT id FROM conversation_items WHERE session_id=? AND type IN (?) AND seq>? AND rewound_at IS NULL ORDER BY seq`: {"s", "compaction", 0},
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
		if !strings.Contains(strings.Join(plan, "\n"), "idx_items_session_type_seq") {
			t.Fatalf("%s\nplan: %v", q, plan)
		}
	}
}
