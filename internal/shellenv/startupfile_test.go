package shellenv

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEveryCommandStartupFile(t *testing.T) {
	home := t.TempDir()
	env := map[string]string{"HOME": home}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	zsh := Shell{Kind: Zsh}
	sys := ""
	for _, p := range []string{"/etc/zshenv", "/etc/zsh/zshenv"} {
		if _, err := os.Stat(p); err == nil {
			sys = p
			break
		}
	}
	if got := zsh.EveryCommandStartupFile(lookup); got != sys {
		t.Fatalf("no .zshenv: %q", got)
	}
	if sys == "" {
		f := filepath.Join(home, ".zshenv")
		if err := os.WriteFile(f, []byte("export A=1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := zsh.EveryCommandStartupFile(lookup); got != f {
			t.Fatalf("~/.zshenv: %q", got)
		}
		zd := t.TempDir()
		env["ZDOTDIR"] = zd
		if got := zsh.EveryCommandStartupFile(lookup); got != "" {
			t.Fatalf("ZDOTDIR without .zshenv: %q", got)
		}
	}
	bash := Shell{Kind: Bash}
	if got := bash.EveryCommandStartupFile(lookup); got != "" {
		t.Fatalf("bash without BASH_ENV: %q", got)
	}
	env["BASH_ENV"] = "/h/env.sh"
	if got := bash.EveryCommandStartupFile(lookup); got != "/h/env.sh" {
		t.Fatalf("BASH_ENV: %q", got)
	}
}
