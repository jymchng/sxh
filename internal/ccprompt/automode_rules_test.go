package ccprompt

import (
	"os"
	"strings"
	"testing"
)

// D353-97: the auto mode rules reminder is Claude Code 2.1.353's, block
// for block (docs/cc-parity/captures/cc-2.1.353/auto-mode-rules/).
func TestAutoModeRulesReminder(t *testing.T) {
	read := func(name string) string {
		t.Helper()
		b, err := os.ReadFile("../../docs/cc-parity/captures/cc-2.1.353/auto-mode-rules/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSuffix(string(b), "\n")
	}
	all := Reminder(AutoModeRules([]string{"Never delete the prod database"}, []string{"Bash(curl:*)", "Read(./secret/**)"}, []string{"Never push to the main branch"}))
	if want := read("reminder-2.1.353-all-rules.txt"); all != want {
		t.Errorf("all lists:\n got %q\nwant %q", all, want)
	}
	deny := Reminder(AutoModeRules(nil, []string{"Bash(curl:*)"}, nil))
	for _, f := range []string{"reminder-2.1.353-deny-only.txt", "reminder-2.1.353-p-auto-deny-only.txt"} {
		if want := read(f); deny != want {
			t.Errorf("%s:\n got %q\nwant %q", f, deny, want)
		}
	}
	if !strings.HasPrefix(all, AutoModeRulesOpen) {
		t.Error("AutoModeRulesOpen is not how the block starts")
	}
	// The block sent with the next prompt after auto mode is entered.
	if mid := read("entering-auto-mid-session-2.1.353.txt"); !strings.Contains(mid, strings.ReplaceAll(deny, "\n", `\n`)+`\n"`) {
		t.Error("the mid-session capture does not hold the deny-only block followed by a newline")
	}
	// Sections with no entry are left out; no entry at all: no reminder.
	soft := AutoModeRules(nil, nil, []string{"x"})
	if strings.Contains(soft, "Always blocked") || strings.Contains(soft, "Denied tool calls") || !strings.HasSuffix(soft, "an exception covers it:\n- x") {
		t.Errorf("soft only: %q", soft)
	}
	if AutoModeRules(nil, nil, nil) != "" {
		t.Error("a reminder with no rule")
	}
}
