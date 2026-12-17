package extensions

import (
	"strings"
	"testing"
)

// D347-25, D347-60: "$N" is one digit, not before ".5" or ",000", not
// after one or two capitals that start a word. The expected lines are
// Claude Code 2.1.351's rendering of the same template with the
// arguments "alpha beta gamma" (live, -p, a local stub).
func TestNumberedPlaceholdersCC347(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"P: [$0] [$1] [$2] [$20] [$1.50] [$1.5] [$1,000] [$1,00] [$1,0000] [ID$1] [x$1] [AB$1] [ABC$1] [aB$1] [$1x] [$12] [$1_] [$ARGUMENTS] [$ARGUMENTS[1]]",
			"P: [alpha] [beta] [gamma] [$20] [$1.50] [$1.5] [$1,000] [beta,00] [beta,0000] [ID$1] [xbeta] [AB$1] [ABCbeta] [aBbeta] [$1x] [$12] [$1_] [alpha beta gamma] [beta]"},
		{"P: [A$1] [_ID$1] [1ID$1] [aID$1] [Ab$1] [ID$1] [$1.] [$1.a] [$1,000.5] [$1,0001] [$1,000,000] [é$1] [ÉA$1] [-AB$1] [A1$1] [$0x] [$9]\nID$1 start",
			"P: [A$1] [_IDbeta] [1IDbeta] [aIDbeta] [Abbeta] [ID$1] [beta.] [beta.a] [$1,000.5] [beta,0001] [$1,000,000] [ébeta] [ÉA$1] [-AB$1] [A1beta] [$0x] [$9]\nID$1 start"},
	} {
		if got := RenderTemplate(c.in, "alpha beta gamma"); got != c.want {
			t.Errorf("\ngot  %q\nwant %q", got, c.want)
		}
	}
}

// D348-62: under -p, a shell expansion that reads piped arguments runs
// only when they are one plain word; otherwise it is left for Claude
// with Claude Code 2.1.348's text (live 2.1.351, piped "one two").
func TestPipedShellExpansion(t *testing.T) {
	body := "A: !`echo got $ARGUMENTS`\nB: !`echo plain`\nC: !`echo q '$0'`\nD: !`echo \"$1\"`\n"
	var ran []string
	run := func(cmd string) (string, error) { ran = append(ran, cmd); return "ran " + cmd, nil }
	skipped := 0
	got, err := RenderWith(body, "one two", RenderOptions{Run: run, Piped: true, PipedSkipped: &skipped})
	if err != nil {
		t.Fatal(err)
	}
	pre := "[shell command not run: it reads arguments that were piped in, so someone else may have written them. If you need this output, run the command with the shell tool, with the arguments quoted as plain text. Where a placeholder stands outside quotes, keep each argument a separate shell word."
	want := "A: " + pre + " The command, before its arguments were filled in: echo got $ARGUMENTS]\nB: ran echo plain\n" +
		"C: " + pre + " Numbered placeholders count from $0, so $1 is the second argument. The command, before its arguments were filled in: echo q '$0']\n" +
		"D: " + pre + " Numbered placeholders count from $0, so $1 is the second argument. The command, before its arguments were filled in: echo \"$1\"]\n"
	if got != want {
		t.Fatalf("\ngot  %q\nwant %q", got, want)
	}
	if skipped != 3 || len(ran) != 1 {
		t.Fatalf("skipped %d, ran %v", skipped, ran)
	}
	// One plain word runs; typed arguments (not piped) always run.
	for _, args := range []string{"one", "a/b.c", "~x", "a@b", "ünï", "a_b"} {
		ran = nil
		if _, err := RenderWith(body, args+"\n", RenderOptions{Run: run, Piped: true}); err != nil || len(ran) != 4 {
			t.Fatalf("%q: ran %v, %v", args, ran, err)
		}
	}
	for _, args := range []string{"a b", "a*", "a,b", "a=b", "$HOME", "it's", `a\b`, "a!b", "a^b"} {
		if PlainPipedArguments(args) {
			t.Errorf("%q is plain", args)
		}
	}
	ran = nil
	if _, err := RenderWith(body, "one two", RenderOptions{Run: run}); err != nil || len(ran) != 4 {
		t.Fatalf("typed: ran %v, %v", ran, err)
	}
	if w := PipedShellWarning("bang"); w != `Warning: /bang didn't run a shell command that reads piped text. To run it, pipe nothing in and type only arguments you trust in the prompt: sxh -p "/bang <arguments>"` {
		t.Fatal(w)
	}
	if strings.Contains(want, "ARGUMENTS: ") {
		t.Fatal("arguments appended")
	}
}
