package keymap

import (
	"reflect"
	"testing"
)

// Claude Code 2.1.352 and 2.1.353 (S352-08, D353-03): the context
// PermissionPrompt holds permissionPrompt:allowBlocked (ctrl+x y),
// permissionPrompt:allowBlockedOnce (ctrl+x o) and, from 2.1.353,
// permissionPrompt:denyBlocked (ctrl+x d); keybindings.json may rebind
// them under Claude Code's names, and sxh's earlier names still load.
func TestBlockedPromptActionsAndRebinding(t *testing.T) {
	k := Default()
	for a, want := range map[Action][]string{
		"permissionPrompt:allowBlocked":     {"ctrl+x y"},
		"permissionPrompt:allowBlockedOnce": {"ctrl+x o"},
		"permissionPrompt:denyBlocked":      {"ctrl+x d"},
	} {
		if got := k.KeysFor(AfterCard, a); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: keys %v, want %v", a, got, want)
		}
	}
	if AfterCardAllowAlways != "permissionPrompt:allowBlocked" || AfterCardAllowOnce != "permissionPrompt:allowBlockedOnce" ||
		AfterCardDeny != "permissionPrompt:denyBlocked" {
		t.Fatal("the actions are not under Claude Code's names")
	}
	// Outside the context the chords do nothing.
	chord := func(k *Keymap, ctx Context, second string) Action {
		t.Helper()
		k.Reset()
		k.Resolve(stack(ctx), key(t, "ctrl+x"), t0)
		return k.Resolve(stack(ctx), key(t, second), t0).Action
	}
	if a := chord(k, AfterCard, "d"); a != AfterCardDeny {
		t.Fatalf("ctrl+x d in the context = %q", a)
	}
	if a := chord(k, Composer, "d"); a == AfterCardDeny {
		t.Fatal("ctrl+x d denies with no prompt shown")
	}

	// Claude Code's file: its context name and action names, the
	// report action (no surface in sxh) read and dropped.
	diags := k.ApplyJSON([]byte(`{"bindings": [{"context": "PermissionPrompt", "bindings": {
	  "ctrl+x n": "permissionPrompt:denyBlocked",
	  "ctrl+x a": "permissionPrompt:allowBlocked",
	  "ctrl+x 1": "permissionPrompt:allowBlockedOnce",
	  "ctrl+x ctrl+r": "permissionPrompt:reportUnwanted",
	  "ctrl+x d": null}}]}`))
	if len(diags) != 0 {
		t.Fatalf("diagnostics: %v", diags)
	}
	if a := chord(k, AfterCard, "n"); a != AfterCardDeny {
		t.Errorf("rebound deny = %q", a)
	}
	if a := chord(k, AfterCard, "a"); a != AfterCardAllowAlways {
		t.Errorf("rebound always = %q", a)
	}
	if a := chord(k, AfterCard, "1"); a != AfterCardAllowOnce {
		t.Errorf("rebound once = %q", a)
	}
	if a := chord(k, AfterCard, "d"); a == AfterCardDeny {
		t.Error("ctrl+x d still denies after null")
	}
	if got := k.KeysFor(AfterCard, AfterCardDeny); len(got) == 0 || got[0] != "ctrl+x n" {
		t.Errorf("deny keys %v, want the user's first", got)
	}

	// sxh's names before 2.1.353.
	old := Default()
	if diags := old.ApplyJSON([]byte(`{"bindings": [{"context": "afterCard", "bindings": {
	  "ctrl+x 1": "afterCard:allowOnce", "ctrl+x a": "afterCard:allowAlways"}}]}`)); len(diags) != 0 {
		t.Fatalf("old names: %v", diags)
	}
	if a := chord(old, AfterCard, "1"); a != AfterCardAllowOnce {
		t.Errorf("old once = %q", a)
	}
	if a := chord(old, AfterCard, "a"); a != AfterCardAllowAlways {
		t.Errorf("old always = %q", a)
	}
}
