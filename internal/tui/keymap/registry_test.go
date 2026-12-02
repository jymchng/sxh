package keymap

import (
	"maps"
	"slices"
	"testing"
)

// isolateRegistry restores the package registry after a test that
// registers things, so other tests keep seeing only the defaults.
func isolateRegistry(t *testing.T) {
	t.Helper()
	reg.mu.Lock()
	contexts := slices.Clone(reg.contexts)
	parents := maps.Clone(reg.parents)
	actions := maps.Clone(reg.actions)
	defaults := slices.Clone(reg.defaults)
	hints := slices.Clone(reg.hints)
	seq := reg.seq
	reg.mu.Unlock()
	t.Cleanup(func() {
		reg.mu.Lock()
		defer reg.mu.Unlock()
		reg.contexts, reg.parents, reg.actions = contexts, parents, actions
		reg.defaults, reg.hints, reg.seq = defaults, hints, seq
	})
}

// TestRegistrationSeam registers a context, action, binding and hints the
// way another package's init() would.
func TestRegistrationSeam(t *testing.T) {
	isolateRegistry(t)
	before := Default()

	const resume Context = "resume"
	const rename Action = "resume:rename"
	RegisterContext(resume, Select)
	RegisterAction(ActionInfo{Name: rename, Description: "Rename the session"})
	RegisterBinding(Binding{Context: resume, Keys: "Ctrl+R", Action: rename, Help: "to rename", Feature: "rename", Order: 35})
	RegisterBinding(Binding{Context: "brandNew", Keys: "x", Action: "brandNew:stop"})
	RegisterHint(Hint{Keys: "&", Text: "for background", Order: 25})

	k := Default()
	if a := resolve(t, k, resume, "ctrl+r"); a != rename {
		t.Errorf("registered binding: %q", a)
	}
	if a := resolve(t, k, resume, "up"); a != SelectPrev {
		t.Errorf("registered parent Select not consulted: %q", a)
	}
	if a := resolve(t, k, resume, "ctrl+o"); a != AppToggleTranscript {
		t.Errorf("Global not consulted: %q", a)
	}
	if k.Parent("brandNew") != Global {
		t.Errorf("implicit context parent = %q", k.Parent("brandNew"))
	}
	if a := resolve(t, k, "brandNew", "x"); a != "brandNew:stop" {
		t.Errorf("implicit context binding: %q", a)
	}
	if info, ok := LookupAction("brandNew:stop"); !ok || info.Name != "brandNew:stop" {
		t.Errorf("implicit action not registered: %+v %v", info, ok)
	}
	if !slices.Contains(Contexts(), resume) || !slices.ContainsFunc(Actions(), func(a ActionInfo) bool { return a.Name == rename }) {
		t.Error("Contexts/Actions do not list registrations")
	}

	// keybindings.json can target the new context and action.
	if diags := k.ApplyJSON([]byte(`{"bindings": [{"context": "resume", "bindings": {"alt+r": "resume:rename"}}]}`)); len(diags) != 0 {
		t.Errorf("ApplyJSON on registered context: %v", diags)
	}
	if a := resolve(t, k, resume, "alt+r"); a != rename {
		t.Errorf("user binding in registered context: %q", a)
	}

	// Hints: ordered among the defaults; the feature gate applies.
	got := render(Default().Hints(func(f string) bool { return f == "rename" || designAvail(f) }))
	want := []string{"/ for commands", "@ for file paths", "& for background", "pgup/pgdn to scroll", "ctrl+r to rename", "ctrl+r to search prompts"}
	if !slices.Equal(got[:len(want)], want) {
		t.Errorf("hints = %q", got)
	}
	if got := render(Default().Hints(func(f string) bool { return f != "rename" })); slices.Contains(got, "ctrl+r to rename") {
		t.Error("gated registered hint shown")
	}

	// A keymap built before the registration does not change.
	if a := resolve(t, before, resume, "ctrl+r"); a != "" {
		t.Errorf("older keymap sees new binding: %q", a)
	}
}

func TestRegisterBindingPanicsOnBadKey(t *testing.T) {
	isolateRegistry(t)
	defer func() {
		if recover() == nil {
			t.Error("RegisterBinding with a malformed key did not panic")
		}
	}()
	RegisterBinding(Binding{Context: Global, Keys: "ctrl+nope", Action: AppRedraw})
}

func TestRegisterContextCycleIsBounded(t *testing.T) {
	isolateRegistry(t)
	RegisterContext("loopA", "loopB")
	RegisterContext("loopB", "loopA")
	k := Default()
	if a := resolve(t, k, "loopA", "ctrl+o"); a != AppToggleTranscript {
		t.Errorf("cyclic parents: %q", a)
	}
}
