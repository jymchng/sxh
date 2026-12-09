package builtin

import "testing"

// Claude Code 2.1.337 (QCt, xxa, Ht): Edit finds old_string through
// curly quotes and \uXXXX escapes, and new_string follows the file.
func TestEditFindsActualString(t *testing.T) {
	for _, c := range []struct {
		name, file, old, repl string
		actual, wantRepl      string
	}{
		{"exact", `say "hi"`, `"hi"`, `"yo"`, `"hi"`, `"yo"`},
		{"curly doubles", "say “hi” now", `say "hi"`, `say "yo" and "bye"`, "say “hi”", "say “yo” and “bye”"},
		{"curly singles", "it’s ‘fine’", `it's 'fine'`, `it's 'ok'`, "it’s ‘fine’", "it’s ‘ok’"},
		{"model wrote curly", `say "hi"`, "say “hi”", "say “yo”", `say "hi"`, "say “yo”"},
		{"escape in old", "café au lait", `café`, `thé`, "café", "thé"},
		{"escape in file", `{"a":"café"}`, "café", "café crème", `café`, `café crème`},
		{"absent", "abc", "x”", "y", "", ""},
	} {
		got := findActualString(c.file, c.old)
		if got != c.actual {
			t.Errorf("%s: actual %q, want %q", c.name, got, c.actual)
			continue
		}
		if got == "" {
			continue
		}
		if r := adaptNewString(c.old, got, c.repl); r != c.wantRepl {
			t.Errorf("%s: new string %q, want %q", c.name, r, c.wantRepl)
		}
	}
}

// Claude Code 2.1.337 (_tr): Grep's own time limit.
func TestGrepTimeLimit(t *testing.T) {
	env := func(m map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
	}
	for _, c := range []struct {
		env  map[string]string
		want string
	}{
		{nil, "20s"},
		{map[string]string{"WSL_DISTRO_NAME": "Ubuntu"}, "1m0s"},
		{map[string]string{"CLAUDE_CODE_GLOB_TIMEOUT_SECONDS": "5"}, "5s"},
		{map[string]string{"CLAUDE_CODE_GLOB_TIMEOUT_SECONDS": "99999"}, "10m0s"},
		{map[string]string{"CLAUDE_CODE_GLOB_TIMEOUT_SECONDS": "0"}, "20s"},
	} {
		if got := grepTimeLimit(env(c.env)).String(); got != c.want {
			t.Errorf("%v: %s, want %s", c.env, got, c.want)
		}
	}
}
