package keymap

import (
	"reflect"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

var t0 = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

// key builds the KeyPressMsg bubbletea delivers for a config keystroke
// (legacy encoding where one exists).
func key(t *testing.T, s string) tea.KeyPressMsg {
	t.Helper()
	m := map[string]tea.KeyPressMsg{
		"enter":        {Code: tea.KeyEnter},
		"shift+enter":  {Code: tea.KeyEnter, Mod: tea.ModShift},
		"tab":          {Code: tea.KeyTab},
		"shift+tab":    {Code: tea.KeyTab, Mod: tea.ModShift},
		"esc":          {Code: tea.KeyEscape},
		"space":        {Code: tea.KeySpace, Text: " "},
		"up":           {Code: tea.KeyUp},
		"down":         {Code: tea.KeyDown},
		"left":         {Code: tea.KeyLeft},
		"pgup":         {Code: tea.KeyPgUp},
		"pgdown":       {Code: tea.KeyPgDown},
		"ctrl+end":     {Code: tea.KeyEnd, Mod: tea.ModCtrl},
		"ctrl+_":       {Code: '_', Mod: tea.ModCtrl},
		"G":            {Code: 'g', ShiftedCode: 'G', Mod: tea.ModShift, Text: "G"},
		"N":            {Code: 'n', ShiftedCode: 'N', Mod: tea.ModShift, Text: "N"},
		"ctrl+shift+c": {Code: 'c', ShiftedCode: 'C', Mod: tea.ModCtrl | tea.ModShift},
	}
	if msg, ok := m[s]; ok {
		return msg
	}
	switch {
	case len(s) == 1:
		return tea.KeyPressMsg{Code: rune(s[0]), Text: s}
	case len(s) == 6 && s[:5] == "ctrl+":
		return tea.KeyPressMsg{Code: rune(s[5]), Mod: tea.ModCtrl}
	case len(s) == 5 && s[:4] == "alt+":
		return tea.KeyPressMsg{Code: rune(s[4]), Mod: tea.ModAlt}
	}
	t.Fatalf("no test key for %q", s)
	return tea.KeyPressMsg{}
}

func stack(cs ...Context) []Context { return cs }

func TestResolvePerContext(t *testing.T) {
	cases := []struct {
		stack []Context
		key   string
		want  Action
	}{
		// Global, and Global as the last fallback of every context.
		{stack(), "ctrl+o", AppToggleTranscript},
		{stack(Global), "alt+p", AppModelPicker},
		{stack(Composer), "ctrl+c", AppInterrupt},
		{stack(Composer), "ctrl+d", AppExit},
		{stack(Composer), "esc", AppEscape},
		{stack(Composer), "shift+tab", AppCycleMode},
		{stack(Composer), "ctrl+end", ScrollBottom},
		{stack(Composer), "pgup", ScrollHalfPageUp},
		{stack(Composer), "ctrl+shift+c", SelectionCopy},
		{stack(Composer), "?", AppShortcuts},
		// Composer.
		{stack(Composer), "enter", ComposerSubmit},
		{stack(Composer), "shift+enter", ComposerNewline},
		{stack(Composer), "ctrl+j", ComposerNewline},
		{stack(Composer), "ctrl+_", ComposerUndo},
		{stack(Composer), "ctrl+g", ComposerExternalEditor},
		{stack(Composer), "ctrl+r", HistorySearchAction},
		{stack(Composer), "ctrl+p", HistoryPrev},
		{stack(Composer), "a", ""},
		{stack(Composer), "ctrl+k", ""}, // fixed text-editing key: not in the keymap
		// Autocomplete → Composer → Global.
		{stack(Autocomplete), "tab", AutocompleteAccept},
		{stack(Autocomplete), "ctrl+p", AutocompletePrev},
		{stack(Autocomplete), "enter", ComposerSubmit},
		{stack(Autocomplete), "ctrl+o", AppToggleTranscript},
		// Transcript overrides Global keys.
		{stack(Transcript), "esc", TranscriptExit},
		{stack(Transcript), "ctrl+o", TranscriptExit},
		{stack(Transcript), "q", TranscriptExit},
		{stack(Transcript), "ctrl+d", TranscriptHalfPageDown},
		{stack(Transcript), "G", TranscriptBottom},
		{stack(Transcript), "g", TranscriptTop},
		{stack(Transcript), "{", TranscriptPrevPrompt},
		{stack(Transcript), "}", TranscriptNextPrompt},
		{stack(Transcript), "N", TranscriptPrevMatch},
		{stack(Transcript), "[", TranscriptPrint},
		{stack(Transcript), "space", TranscriptPageDown},
		{stack(Transcript), "?", TranscriptHelp},
		{stack(Transcript), "pgdown", ScrollHalfPageDown},
		{stack(Transcript), "enter", ""},
		// Select and its children.
		{stack(Select), "enter", SelectAccept},
		{stack(Select), "esc", SelectCancel},
		{stack(Select), "k", SelectPrev},
		{stack(Select), "ctrl+n", SelectNext},
		{stack(Confirm), "tab", ConfirmAmend},
		{stack(Confirm), "up", SelectPrev},
		{stack(Plan), "tab", ConfirmAmend},
		{stack(Plan), "esc", SelectCancel},
		{stack(Tabs), "left", TabsPrev},
		{stack(Tabs), "down", SelectNext},
		{stack(Hub), "ctrl+o", AppToggleTranscript},
		// Unknown contexts fall back to Global only.
		{stack("nope"), "ctrl+o", AppToggleTranscript},
		{stack("nope"), "enter", ""},
	}
	for _, c := range cases {
		k := Default()
		if got := k.Resolve(c.stack, key(t, c.key), t0); got.Action != c.want || got.Pending {
			t.Errorf("Resolve(%v, %s) = %+v, want %q", c.stack, c.key, got, c.want)
		}
	}
}

func TestResolveSelectChooseDigit(t *testing.T) {
	k := Default()
	for _, d := range []string{"1", "5", "9"} {
		r := k.Resolve(stack(Question), key(t, d), t0)
		if r.Action != SelectChoose || r.Key != d {
			t.Errorf("digit %s: %+v", d, r)
		}
	}
	if r := k.Resolve(stack(Select), key(t, "0"), t0); r.Action != "" {
		t.Errorf("0 should be unbound in select: %+v", r)
	}
}

func TestResolveInnermostWins(t *testing.T) {
	k := Default()
	if r := k.Resolve(stack(Select, Composer), key(t, "ctrl+p"), t0); r.Action != SelectPrev {
		t.Errorf("select over composer: %+v", r)
	}
	if r := k.Resolve(stack(Composer, Select), key(t, "ctrl+p"), t0); r.Action != HistoryPrev {
		t.Errorf("composer over select: %+v", r)
	}
	// The whole parent chain of the inner context comes before the outer
	// context: Autocomplete → Composer beats Select for enter.
	if r := k.Resolve(stack(Autocomplete, Select), key(t, "enter"), t0); r.Action != ComposerSubmit {
		t.Errorf("autocomplete chain over select: %+v", r)
	}
	// An inner context's binding beats a Global binding of the same key.
	if r := k.Resolve(stack(Transcript, Composer), key(t, "esc"), t0); r.Action != TranscriptExit {
		t.Errorf("transcript esc: %+v", r)
	}
}

func TestChordPendingAndComplete(t *testing.T) {
	k := Default()
	r := k.Resolve(stack(Composer), key(t, "ctrl+x"), t0)
	if !r.Pending || r.PendingKeys != "ctrl+x" || r.Action != "" {
		t.Fatalf("prefix: %+v", r)
	}
	if got := k.PendingKeys(t0.Add(time.Second)); got != "ctrl+x" {
		t.Errorf("PendingKeys = %q", got)
	}
	r = k.Resolve(stack(Composer), key(t, "ctrl+k"), t0.Add(time.Second))
	if r.Action != AgentsStopAll || r.Seq != "ctrl+x ctrl+k" || r.Key != "ctrl+k" || r.Pending {
		t.Fatalf("global chord from composer: %+v", r)
	}
	if k.PendingKeys(t0.Add(time.Second)) != "" {
		t.Error("chord still pending after completion")
	}
	// A composer chord (second key printing-free "enter").
	k.Resolve(stack(Composer), key(t, "ctrl+x"), t0)
	if r := k.Resolve(stack(Composer), key(t, "enter"), t0); r.Action != ComposerQueueSubmit {
		t.Errorf("ctrl+x enter: %+v", r)
	}
	k.Resolve(stack(Composer), key(t, "ctrl+x"), t0)
	if r := k.Resolve(stack(Composer), key(t, "ctrl+s"), t0); r.Action != ComposerSendNow {
		t.Errorf("ctrl+x ctrl+s: %+v", r)
	}
	// Exactly at the timeout the chord still completes.
	k.Resolve(stack(Global), key(t, "ctrl+x"), t0)
	if r := k.Resolve(stack(Global), key(t, "ctrl+k"), t0.Add(ChordTimeout)); r.Action != AgentsStopAll {
		t.Errorf("at timeout: %+v", r)
	}
}

func TestChordTimeout(t *testing.T) {
	// Claude Code 2.1.341: "3-second timeout between keystrokes".
	if ChordTimeout != 3*time.Second {
		t.Fatalf("ChordTimeout = %v, want 3s", ChordTimeout)
	}
	k := Default()
	k.Resolve(stack(Composer), key(t, "ctrl+x"), t0)
	late := t0.Add(ChordTimeout + time.Millisecond)
	if got := k.PendingKeys(late); got != "" {
		t.Errorf("PendingKeys after timeout = %q", got)
	}
	// ctrl+k alone is not bound (it is the composer's fixed kill-line key).
	if r := k.Resolve(stack(Composer), key(t, "ctrl+k"), late); r.Action != "" || r.Pending || r.Key != "ctrl+k" {
		t.Errorf("after timeout: %+v", r)
	}
	// The prefix was dropped: a later ctrl+k is still plain.
	if r := k.Resolve(stack(Composer), key(t, "ctrl+k"), late); r.Action != "" {
		t.Errorf("prefix not dropped: %+v", r)
	}
}

func TestChordNonMatchingSecondKeyFallsThrough(t *testing.T) {
	k := Default()
	k.Resolve(stack(Composer), key(t, "ctrl+x"), t0)
	if r := k.Resolve(stack(Composer), key(t, "ctrl+o"), t0); r.Action != AppToggleTranscript || r.Seq != "ctrl+o" {
		t.Errorf("ctrl+x ctrl+o: %+v", r)
	}
	k.Resolve(stack(Composer), key(t, "ctrl+x"), t0)
	if r := k.Resolve(stack(Composer), key(t, "a"), t0); r.Action != "" || r.Key != "a" || r.Pending {
		t.Errorf("ctrl+x a should type a: %+v", r)
	}
	// A second ctrl+x restarts the chord.
	k.Resolve(stack(Composer), key(t, "ctrl+x"), t0)
	if r := k.Resolve(stack(Composer), key(t, "ctrl+x"), t0); !r.Pending || r.PendingKeys != "ctrl+x" {
		t.Errorf("ctrl+x ctrl+x: %+v", r)
	}
	if r := k.Resolve(stack(Composer), key(t, "ctrl+k"), t0); r.Action != AgentsStopAll {
		t.Errorf("restarted chord: %+v", r)
	}
	// Reset drops the prefix.
	k.Resolve(stack(Composer), key(t, "ctrl+x"), t0)
	k.Reset()
	if r := k.Resolve(stack(Composer), key(t, "ctrl+k"), t0); r.Action != "" {
		t.Errorf("after Reset: %+v", r)
	}
}

func TestChordOnlyFromContextsThatHaveIt(t *testing.T) {
	k := Default()
	// Transcript has no ctrl+x binding, so the global chords still apply.
	if r := k.Resolve(stack(Transcript), key(t, "ctrl+x"), t0); !r.Pending {
		t.Fatalf("transcript ctrl+x: %+v", r)
	}
	if r := k.Resolve(stack(Transcript), key(t, "enter"), t0); r.Action != "" {
		t.Errorf("ctrl+x enter is a composer chord, not global: %+v", r)
	}
}

func TestKeysFor(t *testing.T) {
	k := Default()
	cases := []struct {
		ctx  Context
		a    Action
		want []string
	}{
		{Composer, ComposerNewline, []string{"ctrl+j", "alt+enter", "shift+enter"}},
		{Composer, ComposerUndo, []string{"ctrl+_", "ctrl+/"}},
		{Composer, AppToggleTranscript, []string{"ctrl+o"}},
		{Autocomplete, AutocompletePrev, []string{"up", "ctrl+p"}},
		{Transcript, AppToggleTranscript, nil}, // shadowed by transcript:exit
		{Transcript, TranscriptExit, []string{"q", "ctrl+o", "esc"}},
		{Select, SelectChoose, []string{"1", "2", "3", "4", "5", "6", "7", "8", "9"}},
		{Global, FooterFocus, nil},
	}
	for _, c := range cases {
		if got := k.KeysFor(c.ctx, c.a); !reflect.DeepEqual(got, c.want) {
			t.Errorf("KeysFor(%s, %s) = %q, want %q", c.ctx, c.a, got, c.want)
		}
	}
}

func TestDefaultTables(t *testing.T) {
	k := Default()
	all := []Action{
		AppInterrupt, AppExit, AppEscape, AppToggleTranscript, AppToggleTodos, AppCycleMode,
		AppModelPicker, AppToggleThinking, AppRedraw, AppSuspend, AppShortcuts, AgentsStopAll,
		ComposerSendNow, ScrollTop, ScrollBottom, ScrollHalfPageUp, ScrollHalfPageDown,
		SelectionCopy, FooterFocus, ComposerSubmit, ComposerNewline, ComposerQueueSubmit,
		ComposerUndo, ComposerExternalEditor, ComposerStash, ComposerPasteImage, HistoryPrev,
		HistoryNext, HistorySearchAction, AutocompleteAccept, AutocompletePrev, AutocompleteNext,
		TranscriptExit, TranscriptScrollUp, TranscriptScrollDown, TranscriptHalfPageUp,
		TranscriptHalfPageDown, TranscriptPageUp, TranscriptPageDown, TranscriptTop,
		TranscriptBottom, TranscriptPrevPrompt, TranscriptNextPrompt, TranscriptSearch,
		TranscriptNextMatch, TranscriptPrevMatch, TranscriptPrint, TranscriptOpenInEditor,
		TranscriptToggleShowAll, TranscriptHelp, TranscriptCopyItem, SelectPrev, SelectNext,
		SelectAccept, SelectCancel, SelectChoose, TabsPrev, TabsNext, ConfirmAmend,
	}
	for _, a := range all {
		info, ok := k.Action(a)
		if !ok || info.Description == "" {
			t.Errorf("action %s: registered=%v description=%q", a, ok, info.Description)
		}
		if info.Fixed != (a == AppInterrupt || a == AppExit) {
			t.Errorf("action %s: Fixed=%v", a, info.Fixed)
		}
	}
	for _, c := range []Context{Global, Composer, Autocomplete, HistorySearch, Transcript, Confirm,
		Select, Tabs, Tasks, Agents, Diff, Plan, Question, Hub, VimNormal, VimVisual} {
		if !k.knownContext(c) {
			t.Errorf("context %s not registered", c)
		}
	}
	// No context binds a key twice, and no chord prefix is bound alone.
	for _, c := range k.Contexts() {
		seen := map[string]bool{}
		for _, b := range k.Bindings(c) {
			if seen[b.Keys] {
				t.Errorf("%s binds %q twice", c, b.Keys)
			}
			seen[b.Keys] = true
		}
		for _, b := range k.Bindings(c) {
			for _, o := range k.Bindings(c) {
				if len(o.Keys) > len(b.Keys) && o.Keys[:len(b.Keys)+1] == b.Keys+" " {
					t.Errorf("%s: %q is bound alone and prefixes %q", c, b.Keys, o.Keys)
				}
			}
		}
	}
}
