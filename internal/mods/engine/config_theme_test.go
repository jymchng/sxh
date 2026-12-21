package engine

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/render"
)

type callEmitter struct {
	mu    sync.Mutex
	calls []map[string]any
}

func (e *callEmitter) Durable(context.Context, string, string, map[string]any) error { return nil }
func (e *callEmitter) Ephemeral(_ context.Context, _, typ string, p map[string]any) {
	if typ != "mods.client_call" {
		return
	}
	e.mu.Lock()
	e.calls = append(e.calls, p)
	e.mu.Unlock()
}

// Claude Code 2.1.353 (D353-83): a theme a plugin sets with
// $.config.set goes to the terminal at once (the "config.set" client
// call, no restart) and the next $.config.list() shows it.
func TestConfigSetThemeAppliesAndLists(t *testing.T) {
	h := open(t, "ev-theme", map[string]string{"f": `export const register = (on) => {}`})
	em := &callEmitter{}
	s := render.NewSession("ev-theme", em, nil, nil)
	s.Bind(h)
	t.Cleanup(s.Close)
	render.Attached = func(context.Context, string) bool { return true }
	t.Cleanup(func() { render.Attached = nil })
	g := &engine{}
	ctx := context.Background()
	DescribeConfigRows(ctx, "ev-theme", []ConfigRowWire{{Key: "theme", Label: "Theme", Kind: "choice", Options: []string{"dark", "light"}, Value: json.RawMessage(`"dark"`)}})
	done := make(chan error, 1)
	go func() { done <- g.SetConfig(ctx, "ev-theme", "f", "theme", "light") }()
	var call map[string]any
	for deadline := time.Now().Add(5 * time.Second); call == nil && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		em.mu.Lock()
		if len(em.calls) > 0 {
			call = em.calls[0]
		}
		em.mu.Unlock()
	}
	if call == nil {
		t.Fatal("no config.set client call")
	}
	args, _ := json.Marshal(call["args"])
	if call["kind"] != "config.set" || string(args) != `{"key":"theme","value":"light"}` {
		t.Fatalf("client call: %v %s", call["kind"], args)
	}
	if !s.Reply(call["call_id"].(string), jsrt.NewObject(), "") {
		t.Fatal("reply not taken")
	}
	if err := <-done; err != nil {
		t.Fatalf("SetConfig: %v", err)
	}
	rows, err := g.ConfigRows(ctx, "ev-theme")
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows: %v %v", rows, err)
	}
	if v, _ := jsrt.Field(rows[0], "value"); v != "light" {
		t.Fatalf("the next $.config.list() holds %v, want light", v)
	}
}
