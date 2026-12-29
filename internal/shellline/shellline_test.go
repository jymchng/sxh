package shellline

import "testing"

// Claude Code 2.1.358's noOutputExpected (live, parity runs oddbash2
// and oddbg7).
func TestNoOutputExpected(t *testing.T) {
	for _, c := range []string{"mv a b", "cp a b", "mkdir d", "rmdir d", "chmod 644 a", "touch t", "ln -s a l", "cd sub", "export A=1", "unset A", "wait",
		"rm t && touch t", "touch t 2>/dev/null", "touch t > log", "touch t >> log", "rm -f t &", "  touch t  ", "touch t;", "touch t\nrm t",
		"mkdir d && cd .", "touch 'a b.txt'", "touch t # note", "export A=1 &"} {
		if !NoOutputExpected(c) {
			t.Errorf("%q: want true", c)
		}
	}
	for _, c := range []string{"", "true", ":", "sleep 0", "rm t; echo x", "echo x > f", "mkdir -p d || true", "mkdir -p d || echo failed", "touch t | cat",
		"FOO=1 touch t", "umask 022", "cat /dev/null", "/bin/touch t", "git init -q g", "touch t || ls", "ls > /dev/null", "(touch t)", "cd /tmp & ls", "A=1 &"} {
		if NoOutputExpected(c) {
			t.Errorf("%q: want false", c)
		}
	}
}
