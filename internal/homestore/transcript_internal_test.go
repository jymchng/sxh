package homestore

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"

	_ "modernc.org/sqlite"
)

// TOOL-87: the text of a result without output names the tool of its
// call, also when the call was written in an earlier pass (looked up in
// the database); a failed command without text reads "Exit code N".
func TestResultModelText(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE conversation_items (id TEXT, session_id TEXT, turn_id TEXT, type TEXT, content TEXT, seq INTEGER, created_at INTEGER);
		INSERT INTO conversation_items VALUES ('i1','ses_1','t1','tool_call','{"call_id":"c1","name":"execute_shell"}',1,0)`); err != nil {
		t.Fatal(err)
	}
	m := &Module{db: db}
	rc := rowContext{toolName: func(id string) string { return m.storedToolName(context.Background(), "ses_1", id) }}
	content := func(s string) map[string]json.RawMessage {
		var c map[string]json.RawMessage
		_ = json.Unmarshal([]byte(s), &c)
		return c
	}
	for _, tc := range []struct {
		text  string
		isErr bool
		c     string
		call  string
		want  string
	}{
		{"", false, `{}`, "c1", "(execute_shell completed with no output)"},
		{"", false, `{}`, "unknown", "(Tool completed with no output)"},
		{"out", false, `{}`, "c1", "out"},
		{"", true, `{"exit_code":143,"timed_out":true,"timeout_ms":1000}`, "c1", "Exit code 143\nCommand timed out after 1s"},
		{" ", true, `{}`, "c1", "Command failed with no output"},
	} {
		if got := resultModelText(tc.text, tc.isErr, content(tc.c), tc.call, rc); got != tc.want {
			t.Errorf("resultModelText(%q, %v, %s) = %q, want %q", tc.text, tc.isErr, tc.c, got, tc.want)
		}
	}
}
