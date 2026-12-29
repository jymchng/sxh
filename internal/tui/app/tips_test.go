package app

import (
	tea "charm.land/bubbletea/v2"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/sxhhome"
)

// CONF-163: the spinner tip line as Claude Code's: "⎿  Tip: …" under the
// spinner of a running turn, an organization's tips with their label,
// excludeDefault, spinnerTipsEnabled false, and the tipsHistory record.
func TestSpinnerTips(t *testing.T) {
	f := cfgFixture(t, map[string]string{"settings.json": `{"spinnerTipsOverride": {"tips": ["Read the runbook first"], "label": "Acme", "excludeDefault": true}}`}, nil)
	f.turnStarted("turn-1", "go")
	f.mustContain("⎿ \u00a0Acme: Read the runbook first")
	g, err := sxhhome.At(f.prefs.Home).ReadGlobal()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := g.TipsHistory["custom-tip-0"]; !ok {
		t.Fatalf("tipsHistory %v", g.TipsHistory)
	}

	f = cfgFixture(t, map[string]string{"settings.json": `{"spinnerTipsEnabled": false}`}, nil)
	f.turnStarted("turn-1", "go")
	if strings.Contains(f.screen(), "Tip:") {
		t.Fatal("a tip with spinnerTipsEnabled false")
	}

	f = cfgFixture(t, nil, nil)
	f.turnStarted("turn-1", "go")
	f.mustContain("⎿ \u00a0Tip: ")

	// A tip longer than the row goes on under its text (Claude Code
	// 2.1.358, live at 60 columns).
	f = cfgFixture(t, map[string]string{"settings.json": `{"spinnerTipsOverride": {"tips": ["Run the long check of every package before you ask for a review"], "excludeDefault": true}}`}, nil)
	f.send(tea.WindowSizeMsg{Width: 60, Height: 20})
	f.turnStarted("turn-1", "go")
	f.mustContain("  ⎿ \u00a0Tip: Run the long check of every package before you ask\n     for a review\n")
}

func TestTipChoiceAndSources(t *testing.T) {
	cands := []Tip{{ID: "a", Cooldown: 3}, {ID: "b"}, {ID: "c", Priority: 2, Cooldown: 5}}
	// c has the priority but was shown 2 sessions ago (cooldown 5).
	if got := pickTip(cands, 10, map[string]int{"c": 8, "b": 9}); got == nil || got.ID != "a" {
		t.Fatalf("pick %+v", got)
	}
	if got := pickTip(cands, 10, map[string]int{"c": 1}); got == nil || got.ID != "c" {
		t.Fatalf("priority pick %+v", got)
	}
	// Never shown wins over shown long ago.
	if got := pickTip([]Tip{{ID: "x"}, {ID: "y"}}, 10, map[string]int{"x": 0}); got.ID != "y" {
		t.Fatalf("never-shown pick %+v", got)
	}

	dir := t.TempDir()
	file := filepath.Join(dir, "tips.json")
	if err := os.WriteFile(file, []byte(`{"tips": ["From the file", {"id": "f1", "text": "File object", "priority": 99}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	user, _ := json.Marshal(map[string]any{"spinnerTipsOverride": map[string]any{
		"tips":     []any{"Plain\ntip", map[string]any{"id": "o1", "text": "Object tip", "cooldownSessions": 4}, map[string]any{"id": "bad id", "text": "dropped"}},
		"tipsFile": file, "label": "  Org  ",
	}})
	f := cfgFixture(t, map[string]string{"settings.json": string(user)}, nil)
	got := f.m.orgTips(tips(f.m))
	var ids []string
	for _, tp := range got {
		ids = append(ids, tp.ID+"="+tp.Label+":"+tp.Text)
	}
	want := "custom-tip-0=Org:Plain tip|org-tip:o1=Org:Object tip|org-tip:file:0=Org:From the file|org-tip:f1=Org:File object"
	if strings.Join(ids, "|") != want {
		t.Fatalf("tips %s", strings.Join(ids, "|"))
	}
	if got[3].Priority != 10 || got[1].Cooldown != 4 {
		t.Fatalf("priority/cooldown %+v", got)
	}
	if f.m.tipsExcludeDefault() {
		t.Fatal("excludeDefault unset")
	}
}
