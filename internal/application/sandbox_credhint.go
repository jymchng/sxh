package application

import (
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sxh-io/sxh/internal/config"
)

// SandboxCredentialWriteHint is what the model reads below a sandboxed
// command that failed to write in a credential folder the sandbox
// hides (Claude Code 2.1.346's words, Linux: there the hidden folder is
// an empty read-only one, so a write fails instead of being lost). The
// files that look missing may exist, so the model must not redo the
// write outside the sandbox on its own.
const SandboxCredentialWriteHint = "The sandbox likely refused a write to a credential folder that it hides. Files that look missing there may exist, so a write outside the sandbox could overwrite them, and a permission prompt would not warn the user. Unlike with other sandbox errors, tell the user this and wait for their answer before writing there outside the sandbox."

// credentialWriteHint returns the note of a sandboxed command's output:
// the hint when the command failed with the read-only error and its
// output names one of the hidden credential folders (denied lists the
// hidden paths of the run). nil where the sandbox does not hide them
// that way.
func credentialWriteHint(denied []string) func(output string, failed bool) string {
	if runtime.GOOS != "linux" {
		return nil
	}
	var hidden []string
	stores, _ := config.CredentialStores("/")
	for _, d := range denied {
		for _, s := range stores {
			// The folders among the known stores (~/.ssh, ~/.aws, …).
			if rel := strings.TrimPrefix(s, "/"); filepath.Ext(rel) != ".json" && rel != ".vault-token" && strings.HasSuffix(d, string(filepath.Separator)+rel) {
				hidden = append(hidden, d)
			}
		}
	}
	if len(hidden) == 0 {
		return nil
	}
	return func(output string, failed bool) string {
		if !failed || !strings.Contains(output, "Read-only file system") {
			return ""
		}
		for _, d := range hidden {
			home := filepath.Dir(d)
			rel := strings.TrimPrefix(d, home)
			if strings.Contains(output, d) || strings.Contains(output, "~"+rel) || strings.Contains(output, strings.TrimPrefix(rel, string(filepath.Separator))+string(filepath.Separator)) {
				return SandboxCredentialWriteHint
			}
		}
		return ""
	}
}
