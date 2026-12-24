package dto

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/procs"
)

// process.get, process.list and process.stop carry log_truncated once
// older output was dropped (docs/protocol/processes.md "Records"); the
// TUI's task detail reads it. The field was on the record and the
// process.exited event only.
func TestFromProcessCarriesLogTruncated(t *testing.T) {
	now := time.Now()
	rec := &procs.Process{ID: "prc_1", SessionID: "s", Status: procs.StatusRunning, StartedAt: now, LogTruncated: true}
	b, err := json.Marshal(FromProcess(rec, now))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"log_truncated":true`) {
		t.Fatalf("no log_truncated in %s", b)
	}
	rec.LogTruncated = false
	b, _ = json.Marshal(FromProcess(rec, now))
	if strings.Contains(string(b), "log_truncated") {
		t.Fatalf("log_truncated present when nothing was dropped: %s", b)
	}
}
