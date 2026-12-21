package cli

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

// OWN-102: the key prompt draws * per character, as Claude Code's mask:"*".
func TestReadMaskedDrawsDots(t *testing.T) {
	var out bytes.Buffer
	got, err := readMasked(strings.NewReader("bigpassword\r"), &out)
	if err != nil || got != "bigpassword" {
		t.Fatalf("got %q, %v", got, err)
	}
	if want := strings.Repeat("*", 11) + "\r\n"; out.String() != want {
		t.Fatalf("echo %q, want %q", out.String(), want)
	}
}

func TestReadMaskedEditing(t *testing.T) {
	cases := []struct{ in, want, echo string }{
		{"ab\x7fc\r", "ac", "**\b \b*\r\n"},
		{"ab\x08\x08\x08x\n", "x", "**\b \b\b \b*\r\n"},
		{"abc\x15de\r", "de", "***\b \b\b \b\b \b**\r\n"},
		{"a\x1b[Db\x1bOCc\r", "abc", "***\r\n"},
		{"k\x01é\r", "ké", "**\r\n"},
		{"tail", "tail", "****\r\n"},
	}
	for _, c := range cases {
		var out bytes.Buffer
		got, err := readMasked(strings.NewReader(c.in), &out)
		if err != nil || got != c.want || out.String() != c.echo {
			t.Errorf("%q: got %q %v echo %q, want %q echo %q", c.in, got, err, out.String(), c.want, c.echo)
		}
	}
}

func TestReadMaskedInterruptAndEOF(t *testing.T) {
	if _, err := readMasked(strings.NewReader("ab\x03"), io.Discard); !errors.Is(err, errMaskedInterrupted) {
		t.Fatalf("Ctrl+C: %v", err)
	}
	if _, err := readMasked(strings.NewReader("\x04"), io.Discard); !errors.Is(err, io.EOF) {
		t.Fatalf("Ctrl+D: %v", err)
	}
	if _, err := readMasked(strings.NewReader(""), io.Discard); !errors.Is(err, io.EOF) {
		t.Fatalf("empty: %v", err)
	}
}
