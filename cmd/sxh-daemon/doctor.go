package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/sxh-io/sxh/internal/settings"
)

// doctorSettingsCommand is the hidden command `sxh doctor` runs to
// validate the settings files of a directory: the client links no
// daemon package (ARCH-01), and Claude Code's doctor needs no running
// daemon. It prints the same view as settings.get's scopes and
// diagnostics, as JSON:
//
//	sxh-daemon doctor-settings [workspace]
const doctorSettingsCommand = "doctor-settings"

type doctorScope struct {
	Scope   string `json:"scope"`
	Path    string `json:"path"`
	Exists  bool   `json:"exists"`
	Loaded  bool   `json:"loaded"`
	Skipped string `json:"skipped,omitempty"`
}

func doctorSettings(args []string, stdout, stderr io.Writer) int {
	ws := "."
	if len(args) > 0 {
		ws = args[0]
	}
	abs, err := filepath.Abs(ws)
	if err != nil {
		fmt.Fprintln(stderr, "sxh-daemon:", err)
		return 1
	}
	home, _ := os.UserHomeDir()
	// Doctor reads the files without a trust prompt, as Claude Code's
	// does: the project and local files are checked in any folder.
	snap := settings.NewStore(settings.ResolvePaths(), nil, home).SnapshotFor(settings.Request{Workspace: abs, Trusted: true})
	out := struct {
		Scopes      []doctorScope         `json:"scopes"`
		Diagnostics []settings.Diagnostic `json:"diagnostics"`
	}{Scopes: []doctorScope{}, Diagnostics: []settings.Diagnostic{}}
	for _, f := range snap.Files {
		if f.File == nil || f.Path == "" {
			continue
		}
		out.Scopes = append(out.Scopes, doctorScope{Scope: string(f.Scope), Path: f.Path, Exists: f.Exists, Loaded: f.Loaded, Skipped: f.Skipped})
	}
	out.Diagnostics = append(out.Diagnostics, snap.Diagnostics...)
	b, _ := json.MarshalIndent(out, "", "  ")
	fmt.Fprintln(stdout, string(b))
	return 0
}
