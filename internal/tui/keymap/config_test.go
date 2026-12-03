package keymap

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func resolve(t *testing.T, k *Keymap, ctx Context, s string) Action {
	t.Helper()
	k.Reset()
	return k.Resolve(stack(ctx), key(t, s), t0).Action
}

func kinds(ds []Diagnostic) []DiagKind {
	out := make([]DiagKind, 0, len(ds))
	for _, d := range ds {
		out = append(out, d.Kind)
	}
	return out
}

func TestApplyJSONRebindUnbindCommand(t *testing.T) {
	k := Default()
	diags := k.ApplyJSON([]byte(`{
	  "version": 1,
	  "bindings": [
	    {"context": "global", "bindings": {
	      "alt+h": "command:status",
	      "ctrl+x ctrl+d": "command:diff",
	      "alt+p": null,
	      "ctrl+o": null,
	      "alt+o": "app:toggleTranscript"
	    }},
	    {"context": "composer", "bindings": {
	      "ctrl+s": "history:search",
	      "shift+enter": null
	    }},
	    {"context": "transcript", "bindings": {"Ctrl+F": "transcript:pageDown"}}
	  ]
	}`))
	if len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if a := resolve(t, k, Composer, "alt+h"); a != "command:status" || !a.IsCommand() || a.Command() != "status" {
		t.Errorf("alt+h = %q", a)
	}
	if a := resolve(t, k, Composer, "alt+p"); a != "" {
		t.Errorf("alt+p still bound to %q", a)
	}
	if a := resolve(t, k, Composer, "ctrl+o"); a != "" {
		t.Errorf("ctrl+o still bound to %q", a)
	}
	if a := resolve(t, k, Composer, "alt+o"); a != AppToggleTranscript {
		t.Errorf("alt+o = %q", a)
	}
	if a := resolve(t, k, Composer, "ctrl+s"); a != HistorySearchAction {
		t.Errorf("ctrl+s = %q", a)
	}
	if a := resolve(t, k, Composer, "ctrl+r"); a != HistorySearchAction {
		t.Errorf("default ctrl+r lost: %q", a)
	}
	if a := resolve(t, k, Composer, "shift+enter"); a != "" {
		t.Errorf("shift+enter = %q", a)
	}
	if a := resolve(t, k, Transcript, "ctrl+f"); a != TranscriptPageDown {
		t.Errorf("ctrl+f = %q", a)
	}
	k.Resolve(stack(Composer), key(t, "ctrl+x"), t0)
	if r := k.Resolve(stack(Composer), key(t, "ctrl+d"), t0); r.Action != "command:diff" {
		t.Errorf("chord ctrl+x ctrl+d = %+v", r)
	}
	// User keys come first for the action, defaults after.
	if got := k.KeysFor(Composer, HistorySearchAction); !reflect.DeepEqual(got, []string{"ctrl+s", "ctrl+r"}) {
		t.Errorf("KeysFor history:search = %q", got)
	}
}

func TestApplyJSONDiagnostics(t *testing.T) {
	cases := []struct {
		name string
		json string
		want []DiagKind
		key  string // Diagnostic.Key of the first diagnostic, when set
	}{
		{"invalid JSON", `{"bindings": [`, []DiagKind{DiagFile}, ""},
		{"wrong shape", `{"bindings": {"context": "global"}}`, []DiagKind{DiagFile}, ""},
		{"version", `{"version": 2, "bindings": []}`, []DiagKind{DiagVersion}, ""},
		{"unknown context", `{"bindings": [{"context": "nowhere", "bindings": {"alt+h": "app:redraw"}}]}`, []DiagKind{DiagUnknownContext}, ""},
		{"missing context", `{"bindings": [{"bindings": {"alt+h": "app:redraw"}}]}`, []DiagKind{DiagUnknownContext}, ""},
		{"unknown action", `{"bindings": [{"context": "global", "bindings": {"alt+h": "app:nope"}}]}`, []DiagKind{DiagUnknownAction}, "alt+h"},
		{"empty command", `{"bindings": [{"context": "global", "bindings": {"alt+h": "command:"}}]}`, []DiagKind{DiagUnknownAction}, "alt+h"},
		{"malformed key", `{"bindings": [{"context": "global", "bindings": {"ctrl+banana": "app:redraw"}}]}`, []DiagKind{DiagMalformed}, "ctrl+banana"},
		{"malformed value", `{"bindings": [{"context": "global", "bindings": {"alt+h": 3}}]}`, []DiagKind{DiagMalformed}, "alt+h"},
		{"bindings not an object", `{"bindings": [{"context": "global", "bindings": ["alt+h"]}]}`, []DiagKind{DiagMalformed}, ""},
		{"reserved ctrl+c", `{"bindings": [{"context": "global", "bindings": {"ctrl+c": "app:redraw"}}]}`, []DiagKind{DiagReserved}, "ctrl+c"},
		{"reserved unbind", `{"bindings": [{"context": "global", "bindings": {"ctrl+d": null}}]}`, []DiagKind{DiagReserved}, "ctrl+d"},
		{"reserved others", `{"bindings": [{"context": "composer", "bindings": {
			"ctrl+m": "app:redraw", "ctrl+[": "app:redraw", "ctrl+i": "app:redraw", "ctrl+h": "app:redraw"}}]}`,
			[]DiagKind{DiagReserved, DiagReserved, DiagReserved, DiagReserved}, "ctrl+m"},
		{"reserved chord prefix", `{"bindings": [{"context": "global", "bindings": {"ctrl+c ctrl+x": "app:redraw"}}]}`, []DiagKind{DiagReserved}, "ctrl+c ctrl+x"},
		{"fixed action", `{"bindings": [{"context": "global", "bindings": {"alt+q": "app:interrupt"}}]}`, []DiagKind{DiagFixed}, "alt+q"},
		{"conflict same spelling", `{"bindings": [{"context": "global", "bindings": {"alt+h": "app:redraw", "alt+h": "app:suspend"}}]}`, []DiagKind{DiagConflict}, "alt+h"},
		{"conflict normalised", `{"bindings": [{"context": "transcript", "bindings": {"shift+g": "transcript:top", "G": "transcript:bottom"}}]}`, []DiagKind{DiagConflict}, "G"},
		{"conflict across blocks", `{"bindings": [{"context": "global", "bindings": {"alt+h": "app:redraw"}}, {"context": "Global", "bindings": {"Alt+H": "app:suspend"}}]}`, []DiagKind{DiagConflict}, "Alt+H"},
		{"chord prefix bound alone", `{"bindings": [{"context": "composer", "bindings": {"ctrl+g ctrl+a": "app:redraw"}}]}`, []DiagKind{DiagChordPrefix}, "ctrl+g ctrl+a"},
		{"key prefixes a chord", `{"bindings": [{"context": "global", "bindings": {"ctrl+x": "app:redraw"}}]}`, []DiagKind{DiagChordPrefix}, "ctrl+x"},
		{"chord starts printing", `{"bindings": [{"context": "global", "bindings": {"a b": "app:redraw"}}]}`, []DiagKind{DiagChordPrinting}, "a b"},
		{"not bound here", `{"bindings": [{"context": "composer", "bindings": {"alt+p": null}}]}`, []DiagKind{DiagNotBound}, "alt+p"},
		{"several, rest applied", `{"bindings": [{"context": "global", "bindings": {"ctrl+c": "app:redraw", "alt+h": "app:redraw", "alt+j": "x:y"}}]}`,
			[]DiagKind{DiagReserved, DiagUnknownAction}, "ctrl+c"},
	}
	for _, c := range cases {
		k := Default()
		diags := k.ApplyJSON([]byte(c.json))
		if got := kinds(diags); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: kinds %v, want %v (%v)", c.name, got, c.want, diags)
			continue
		}
		if c.key != "" && diags[0].Key != c.key {
			t.Errorf("%s: Key %q, want %q", c.name, diags[0].Key, c.key)
		}
		for _, d := range diags {
			if d.Message == "" || d.String() == "" {
				t.Errorf("%s: empty message in %+v", c.name, d)
			}
		}
		// Defaults stay in force for everything the file got wrong.
		for _, chk := range []struct {
			ctx  Context
			key  string
			want Action
		}{
			{Global, "ctrl+c", AppInterrupt},
			{Composer, "ctrl+d", AppExit},
			{Composer, "enter", ComposerSubmit},
			{Composer, "ctrl+g", ComposerExternalEditor},
			{Composer, "alt+p", AppModelPicker},
			{Transcript, "{", TranscriptPrevPrompt},
		} {
			if a := resolve(t, k, chk.ctx, chk.key); a != chk.want {
				t.Errorf("%s: %s %s = %q, want default %q", c.name, chk.ctx, chk.key, a, chk.want)
			}
		}
	}
	// The valid entry next to broken ones was applied.
	k := Default()
	k.ApplyJSON([]byte(`{"bindings": [{"context": "global", "bindings": {"ctrl+c": "app:redraw", "alt+h": "app:redraw"}}]}`))
	if a := resolve(t, k, Global, "alt+h"); a != AppRedraw {
		t.Errorf("valid entry skipped: alt+h = %q", a)
	}
	// Conflict: the first one wins.
	k = Default()
	k.ApplyJSON([]byte(`{"bindings": [{"context": "transcript", "bindings": {"shift+g": "transcript:top", "G": "transcript:search"}}]}`))
	if a := resolve(t, k, Transcript, "G"); a != TranscriptTop {
		t.Errorf("conflict winner: G = %q", a)
	}
}

func TestApplyJSONUnbindsBeforeBinds(t *testing.T) {
	k := Default()
	// Binding ctrl+x alone is listed before the unbinds that free it.
	diags := k.ApplyJSON([]byte(`{"bindings": [{"context": "global", "bindings": {
	  "ctrl+x": "app:redraw",
	  "ctrl+x ctrl+k": null,
	  "ctrl+x ctrl+s": null
	}}]}`))
	if len(diags) != 0 {
		t.Fatalf("diagnostics: %v", diags)
	}
	if r := k.Resolve(stack(Global), key(t, "ctrl+x"), t0); r.Action != AppRedraw || r.Pending {
		t.Errorf("ctrl+x = %+v", r)
	}
}

func TestApplyJSONClaudeCodeContextNames(t *testing.T) {
	k := Default()
	diags := k.ApplyJSON([]byte(`{"bindings": [
	  {"context": "Chat", "bindings": {"alt+h": "command:help"}},
	  {"context": "HISTORYSEARCH", "bindings": {"alt+n": "history:next"}},
	  {"context": "ModelPicker", "bindings": {"alt+k": "select:prev"}}
	]}`))
	if len(diags) != 0 {
		t.Fatalf("diagnostics: %v", diags)
	}
	if a := resolve(t, k, Composer, "alt+h"); a != "command:help" {
		t.Errorf("Chat alias: %q", a)
	}
	if a := resolve(t, k, HistorySearch, "alt+n"); a != HistoryNext {
		t.Errorf("case-insensitive context: %q", a)
	}
	// KEY-09: ModelPicker is its own context: the binding applies in the
	// model picker, not in every list.
	if a := resolve(t, k, ModelPicker, "alt+k"); a != SelectPrev {
		t.Errorf("ModelPicker context: %q", a)
	}
	if a := resolve(t, k, Select, "alt+k"); a != "" {
		t.Errorf("a ModelPicker binding leaked into select: %q", a)
	}
	// The picker still gets the generic select keys through its parents.
	if a := resolve(t, k, ModelPicker, "down"); a != SelectNext {
		t.Errorf("ModelPicker inherits select: %q", a)
	}
	for _, name := range []string{"EffortSlider", "ThemePicker", "Help", "MessageSelector"} { // Settings (the config dialog) is checked in the app tests
		if diags := k.ApplyJSON([]byte(`{"bindings": [{"context": "` + name + `", "bindings": {"alt+j": "select:next"}}]}`)); len(diags) != 0 {
			t.Errorf("%s: %v", name, diags)
		}
	}
}

func TestDiagnosticString(t *testing.T) {
	d := Diagnostic{Context: "global", Key: "ctrl+c", Message: "ctrl+c is reserved and cannot be rebound", Kind: DiagReserved}
	if got, want := d.String(), `global "ctrl+c": ctrl+c is reserved and cannot be rebound`; got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
	if got := (Diagnostic{Message: "invalid JSON: x"}).String(); got != "invalid JSON: x" {
		t.Errorf("String() = %q", got)
	}
}

func TestLoadFile(t *testing.T) {
	dir := t.TempDir()

	k, diags := LoadFile(filepath.Join(dir, "missing.json"))
	if diags != nil || resolve(t, k, Composer, "enter") != ComposerSubmit {
		t.Errorf("missing file: %v", diags)
	}

	broken := filepath.Join(dir, "broken.json")
	if err := os.WriteFile(broken, []byte(`{"version": 1, "bindings": [ {`), 0o600); err != nil {
		t.Fatal(err)
	}
	k, diags = LoadFile(broken)
	if len(diags) != 1 || diags[0].Kind != DiagFile {
		t.Errorf("broken file: %v", diags)
	}
	if resolve(t, k, Global, "alt+p") != AppModelPicker {
		t.Error("broken file lost the defaults")
	}

	empty := filepath.Join(dir, "empty.json")
	if err := os.WriteFile(empty, []byte("\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, diags = LoadFile(empty); diags != nil {
		t.Errorf("empty file: %v", diags)
	}

	if _, diags = LoadFile(dir); len(diags) != 1 || diags[0].Kind != DiagFile {
		t.Errorf("unreadable (a directory): %v", diags)
	}

	good := filepath.Join(dir, "keybindings.json")
	if err := os.WriteFile(good, []byte(`{"version":1,"bindings":[{"context":"global","bindings":{"alt+h":"command:status","alt+p":null}}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	k, diags = LoadFile(good)
	if len(diags) != 0 || resolve(t, k, Composer, "alt+h") != "command:status" || resolve(t, k, Composer, "alt+p") != "" {
		t.Errorf("good file: %v", diags)
	}
}

func TestJSONRoundTrip(t *testing.T) {
	k := Default()
	out := k.JSON()
	var shape struct {
		Version  int `json:"version"`
		Bindings []struct {
			Context  string            `json:"context"`
			Bindings map[string]string `json:"bindings"`
		} `json:"bindings"`
	}
	if err := json.Unmarshal(out, &shape); err != nil {
		t.Fatalf("JSON() is not valid JSON: %v\n%s", err, out)
	}
	if shape.Version != 1 || len(shape.Bindings) == 0 || shape.Bindings[0].Context != "global" {
		t.Fatalf("unexpected shape: %s", out)
	}
	if shape.Bindings[0].Bindings["ctrl+x ctrl+k"] != string(AgentsStopAll) {
		t.Errorf("chord missing from JSON: %s", out)
	}
	if !strings.Contains(string(out), `"ctrl+_": "composer:undo"`) {
		t.Errorf("canonical keys not printed as-is:\n%s", out)
	}
	// Reloading the default table is a silent no-op, even for the
	// reserved keys it lists.
	k2 := Default()
	if diags := k2.ApplyJSON(out); len(diags) != 0 {
		t.Fatalf("reloading JSON(): %v", diags)
	}
	for _, c := range k.Contexts() {
		if !reflect.DeepEqual(k.Bindings(c), k2.Bindings(c)) {
			t.Errorf("%s changed after reload", c)
		}
	}
	// A customised table prints its user bindings first and reloads clean.
	k3 := Default()
	k3.ApplyJSON([]byte(`{"bindings":[{"context":"composer","bindings":{"ctrl+s":"history:search","alt+h":"command:status"}}]}`))
	out3 := k3.JSON()
	if !strings.Contains(string(out3), "\"context\": \"composer\",\n      \"bindings\": {\n        \"ctrl+s\": \"history:search\",\n        \"alt+h\": \"command:status\",") {
		t.Errorf("user bindings not first:\n%s", out3)
	}
	k4 := Default()
	if diags := k4.ApplyJSON(out3); len(diags) != 0 {
		t.Errorf("reloading customised JSON(): %v", diags)
	}
	if resolve(t, k4, Composer, "ctrl+s") != HistorySearchAction || resolve(t, k4, Composer, "alt+h") != "command:status" {
		t.Error("customised table did not reload")
	}
}
