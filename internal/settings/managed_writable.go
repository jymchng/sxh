package settings

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
)

// Managed settings files this account can change (Claude Code 2.1.337
// and later check who can write its managed files; 2.1.346's words:
// "this account could change one of them, or a folder on the way to it
// from / (root always can, and a check that gets no answer counts as
// can). Give them to another account, closed to this one (0644, folders
// 0755)"). A policy file its subject can rewrite is no policy, so sxh
// says so in /status and sxh doctor. The file stays in effect: sxh has
// no other source that would stand in its place.

// accountCanWrite reports whether the current account can change path
// (write permission by owner, group or everyone). Replaced in tests.
var accountCanWrite = canWrite

// managedChangeable returns the first of the managed files (the base
// file and its drop-ins) that this account could change, itself or
// through a folder on the way to it from /; "" when there is none, when
// the account is root, or when the files are a test's.
func managedChangeable(managed string, dropIns []string) string {
	if managed == "" || os.Geteuid() == 0 || testing.Testing() {
		// A test's managed file lies in its own temporary folder.
		return ""
	}
	if _, _, overridden := config.ManagedSettingsOverride(); overridden {
		return ""
	}
	return changeable(append([]string{managed}, dropIns...))
}

func changeable(files []string) string {
	for _, f := range files {
		if _, err := os.Lstat(f); err != nil {
			continue
		}
		for p := filepath.Clean(f); ; p = filepath.Dir(p) {
			if accountCanWrite(p) {
				return f
			}
			if p == filepath.Dir(p) {
				break
			}
		}
	}
	return ""
}

// managedChangeableNote is the warning about such a file.
func managedChangeableNote(file string) Diagnostic {
	return Diagnostic{
		Scope: ScopeManaged, File: file, Severity: SeverityWarning, Kind: KindNote, StatusOnly: true,
		Message: "Managed settings: this account could change " + file + ", or a folder on the way to it from / (root always can). " +
			"Give them to another account, closed to this one (0644, folders 0755).",
	}
}
