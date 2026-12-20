package main

import (
	"bytes"
	"testing"

	"github.com/sxh-io/sxh/internal/sxhhome"
)

// D352-07: print mode names a config directory variable that still
// holds "~" on standard error, and says nothing for a full path.
func TestConfigDirWarning(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(sxhhome.EnvDir, "~/.cfg")
	var b bytes.Buffer
	configDirWarning(&b)
	if want := "SXH_CONFIG_DIR needs a full path. ~ isn't expanded, so " + home + "/.sxh is used\n"; b.String() != want {
		t.Errorf("warning = %q, want %q", b.String(), want)
	}
	b.Reset()
	t.Setenv(sxhhome.EnvDir, home)
	configDirWarning(&b)
	if b.Len() != 0 {
		t.Errorf("a full path was warned about: %q", b.String())
	}
}
