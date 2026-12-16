package application

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// refReminderCounts is the task reminder's count as it was before
// PERF-DMN-04: the newest 2,000 items read with their contents at every
// call. The incremental, metadata-only count must give the same numbers.
func refReminderCounts(ctx context.Context, db *sqlite.DB, sessionID string) (sinceUse, sinceReminder int) {
	rows, err := db.SQL().QueryContext(ctx,
		`SELECT type, content FROM conversation_items WHERE session_id = ? ORDER BY seq DESC LIMIT 2000`, sessionID)
	if err != nil {
		return 0, 0
	}
	defer rows.Close()
	usedSeen, reminderSeen := false, false
	inResponse, responseUsed := false, false
	end := func() {
		if !inResponse {
			return
		}
		usedSeen = usedSeen || responseUsed
		if !usedSeen {
			sinceUse++
		}
		if !reminderSeen {
			sinceReminder++
		}
		inResponse, responseUsed = false, false
	}
	for rows.Next() {
		var typ, content string
		if rows.Scan(&typ, &content) != nil {
			break
		}
		switch conversation.ItemType(typ) {
		case conversation.AssistantMessage, conversation.Reasoning:
			inResponse = true
			continue
		case conversation.ToolCall:
			inResponse = true
			var c struct {
				Name string `json:"name"`
			}
			if json.Unmarshal([]byte(content), &c) == nil {
				switch c.Name {
				case builtin.TaskCreateName, builtin.TaskUpdateName, "TodoWrite":
					responseUsed = true
				}
			}
			continue
		}
		end()
		if (usedSeen || sinceUse >= reminderTurnsSinceWrite) && (reminderSeen || sinceReminder >= reminderTurnsBetweenReminders) {
			return sinceUse, sinceReminder
		}
		switch conversation.ItemType(typ) {
		case conversation.Compaction:
			return sinceUse, sinceReminder
		case conversation.APISystem:
			var c struct {
				Kind string `json:"kind"`
			}
			if json.Unmarshal([]byte(content), &c) == nil && c.Kind == NoticeTaskReminder {
				reminderSeen = true
			}
		}
	}
	end()
	return sinceUse, sinceReminder
}

// TestTaskReminderIncrementalMatchesFullScan (PERF-DMN-04): random
// sessions grown in batches (long tool runs, reminders, compactions,
// malformed contents, more than the 2,000-item window); after every
// batch the incremental count equals the full scan.
func TestTaskReminderIncrementalMatchesFullScan(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	noTitle := false
	cfg.Agents.AutoName = &noTitle
	cfg.DataDir = dir
	cfg.Database.Path = filepath.Join(dir, "app.db")
	cfg.Socket.Path = filepath.Join(dir, "app.sock")
	cfg.HTTP.Enabled = false
	cfg.Artifacts.Dir = filepath.Join(dir, "art")
	cfg.Log.Level = "error"
	cfg.Workers.Embedded = 1
	ctx := context.Background()
	s, err := New(ctx, &cfg, observability.NewNopLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close(context.Background()) }()
	tm, ok := s.Module(tasksModuleName).(*tasksModule)
	if !ok {
		t.Fatal("no tasks module")
	}
	rng := rand.New(rand.NewSource(7))
	item := func(sid string) *conversation.Item {
		var typ conversation.ItemType
		var content string
		switch r := rng.Intn(100); {
		case r < 25:
			typ, content = conversation.AssistantMessage, `{"text":"ok"}`
		case r < 30:
			typ, content = conversation.Reasoning, `{"text":"hmm"}`
		case r < 60:
			name := []string{"Read", "Bash", "Grep", builtin.TaskCreateName, builtin.TaskUpdateName, "TodoWrite"}[rng.Intn(6)]
			if rng.Intn(4) != 0 && name != "Read" {
				name = "Read" // task tools stay rare
			}
			typ, content = conversation.ToolCall, fmt.Sprintf(`{"name":%q,"arguments":{"file_path":"/x"}}`, name)
			if rng.Intn(50) == 0 {
				content = `{"name": "TaskCreate"` // malformed
			}
		case r < 80:
			typ, content = conversation.ToolResult, `{"output":"x"}`
		case r < 88:
			typ, content = conversation.UserMessage, `{"text":"go on"}`
		case r < 96:
			kind := []string{NoticeTaskReminder, "date_change", "skills"}[rng.Intn(3)]
			typ, content = conversation.APISystem, fmt.Sprintf(`{"kind":%q,"text":"t"}`, kind)
			if rng.Intn(30) == 0 {
				content = `not json`
			}
		default:
			if rng.Intn(4) == 0 {
				typ, content = conversation.Compaction, `{"summary":"s","through_seq":1}`
			} else {
				typ, content = conversation.UserMessage, `{"text":"x"}`
			}
		}
		return &conversation.Item{ID: domain.NewItemID(), SessionID: sid, Type: typ, Content: json.RawMessage(content)}
	}
	for round := 0; round < 3; round++ {
		sess, err := s.SessionCreate(ctx, fmt.Sprint("r", round), filepath.Join(dir, "ws"), "")
		if err != nil {
			t.Fatal(err)
		}
		for batch := 0; batch < 60; batch++ {
			n := 1 + rng.Intn(12)
			if batch%20 == 7 {
				n = 900 // past the window in one go
			}
			err := s.db.WithTx(ctx, func(tx *sqlite.Tx) error {
				for i := 0; i < n; i++ {
					if err := s.repos.Items.AppendTx(ctx, tx, item(sess.ID)); err != nil {
						return err
					}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if batch%3 == 0 { // calls do not come after every append
				continue
			}
			u1, r1 := tm.reminderCounts(ctx, sess.ID)
			u2, r2 := refReminderCounts(ctx, s.db, sess.ID)
			if u1 != u2 || r1 != r2 {
				t.Fatalf("round %d batch %d: incremental (%d, %d), full scan (%d, %d)", round, batch, u1, r1, u2, r2)
			}
		}
	}
}
