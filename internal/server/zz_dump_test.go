package server

import (
	"encoding/json"
	"os"
	"testing"
)

func TestZZDumpTools(t *testing.T) {
	d := newTestDaemon(t)
	var tools struct {
		Tools []map[string]any `json:"tools"`
	}
	if err := rpc(t, d, "tools.list", map[string]any{}, &tools); err != nil {
		t.Fatal(err)
	}
	b, _ := json.MarshalIndent(tools.Tools, "", " ")
	_ = os.WriteFile(os.Getenv("ZZ_OUT"), b, 0o644)
}
