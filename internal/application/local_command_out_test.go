package application

import "testing"

// Claude Code 2.1.354 (live, captures/cc-2.1.354/told/zbr, zst): /clear's
// record has an empty output, /compact's is dim, for the model too.
func TestLocalCommandOutputs354(t *testing.T) {
	out := func(cmd, stdout string) string { return LocalCommandBlocks(cmd, "", &stdout, nil)[2] }
	for cmd, want := range map[string]string{
		out("clear", ""):                "<local-command-stdout></local-command-stdout>",
		out("theme", ""):                "<local-command-stdout>(no content)</local-command-stdout>",
		out("compact", "Compacted (x)"): "<local-command-stdout>\x1b[2mCompacted (x)\x1b[22m</local-command-stdout>",
	} {
		if cmd != want {
			t.Errorf("%q, want %q", cmd, want)
		}
	}
}
