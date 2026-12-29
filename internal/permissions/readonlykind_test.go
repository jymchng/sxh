package permissions

import "testing"

// Claude Code 2.1.358, live (parity scenario oddkinds, one command a
// run): the commands a result's tool_calls counts as read_only.
func TestReadOnlyShellKind(t *testing.T) {
	readOnly := []string{
		"echo one", "ls /tmp >/dev/null && echo listed", "ls /tmp", "ls", "ls >/dev/null", "ls 2>/dev/null", "ls 2>&1",
		"cat notes.txt", "cat notes.txt | wc -l", "pwd", "date", "git status", "true", "cd sub && ls", "sleep 0.1",
		"grep alpha notes.txt", "find . -name '*.txt'", "wc -l notes.txt", "head -1 notes.txt", "echo a\necho b", "which ls",
		"uname -a", "sed -n 1p notes.txt", "ls /etc", "cat /etc/hostname", "ls; pwd", "ls nope || echo no",
		"test -f notes.txt && echo yes", "wc -l < notes.txt", "echo *.txt", "echo ~",
	}
	mayChange := []string{
		"echo ${FOO:-unset} one", "echo hi > out.txt", "echo hi >> out.txt", "echo $HOME", `echo "$(date)"`, "exit 3",
		"echo two; exit 3", "rm -f nothing", "echo a &", "FOO=1 echo x", "env", "printenv HOME", "mkdir d", "touch f",
		"sed -i s/a/b/ notes.txt", "python3 -c 'print(1)'", "", "# nothing",
	}
	// Claude Code runs `cat <<< hi` without a rule and counts it as
	// read_only; sxh asks before a here-string (it is stricter there),
	// so the call counts as may_change.
	if ReadOnlyShellKind("cat <<< hi") {
		t.Error("a here-string counts as read_only: does it run without a rule now?")
	}
	// An open single quote: Claude Code counts the command as it would
	// with the quote closed (live, oddbash and one command a run); the
	// permission check itself still does not take it for read-only.
	for _, c := range []string{"echo 'unterminated", "ls 'x", "cat 'notes.txt", "echo 'a' 'b", "echo a'", "echo 'unterminated; rm x"} {
		if !ReadOnlyShellKind(c) {
			t.Errorf("%q counts as may_change, Claude Code: read_only", c)
		}
		if ReadOnlyShellCommand(c) {
			t.Errorf("%q is taken for read-only by the permission check", c)
		}
	}
	for _, c := range []string{`echo hi \`, `cat notes.txt \`, `echo "unterminated`, "echo `date"} {
		if ReadOnlyShellKind(c) {
			t.Errorf("%q counts as read_only, Claude Code: may_change", c)
		}
	}
	for _, c := range []string{"rm 'x", "echo \"it's", "echo it\\'s 'x' > 'out"} {
		if ReadOnlyShellKind(c) {
			t.Errorf("%q counts as read_only", c)
		}
	}
	for _, c := range readOnly {
		if !ReadOnlyShellKind(c) {
			t.Errorf("%q counts as may_change, Claude Code: read_only", c)
		}
	}
	for _, c := range mayChange {
		if ReadOnlyShellKind(c) {
			t.Errorf("%q counts as read_only, Claude Code: may_change", c)
		}
	}
}
