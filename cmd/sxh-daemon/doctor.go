package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/settings"
)

// doctorSettingsCommand is the hidden command `sxh doctor` runs to
// validate the settings files of a directory: the client links no
// daemon package (ARCH-01), and Claude Code's doctor needs no running
// daemon. It prints the files and Claude Code's "Invalid settings"
// lines (settings.Check, settings.DoctorLines) as JSON:
//
//	sxh-daemon doctor-settings [workspace]
//
// The daemon's flag settings ($SXH_DAEMON_SETTINGS, which `sxh
// --daemon-settings <file> doctor` sets) are validated too: their
// per-session keys are a settings layer of every session.
const doctorSettingsCommand = "doctor-settings"

type doctorOutput struct {
	Files  []settings.FileStatus      `json:"files"`
	Errors []settings.ValidationError `json:"errors"`
	Lines  []string                   `json:"lines"`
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
	// Doctor reads the files without a trust prompt, as Claude Code's
	// does: the project and local files are checked in any folder.
	rep := settings.Check(settings.CheckOptions{Paths: settings.ResolvePaths(), Workspace: abs, Trusted: true})
	out := doctorOutput{Files: rep.Files, Errors: rep.Errors}
	if v := os.Getenv(config.EnvSettings); v != "" {
		f, errs := flagSettingsErrors(v)
		if f != nil {
			out.Files = append(out.Files, *f)
		}
		out.Errors = append(out.Errors, errs...)
	}
	if out.Files == nil {
		out.Files = []settings.FileStatus{}
	}
	if out.Errors == nil {
		out.Errors = []settings.ValidationError{}
	}
	out.Lines = settings.DoctorLines(out.Errors)
	if out.Lines == nil {
		out.Lines = []string{}
	}
	b, _ := json.MarshalIndent(out, "", "  ")
	fmt.Fprintln(stdout, string(b))
	return 0
}

// flagSettingsErrors validates the per-session keys of the daemon's flag
// settings (a file or a JSON object) as a settings file of the flag
// scope. The daemon's own keys (daemon, providers, model, sandbox) are
// checked by config.LoadRuntime, which `sxh doctor` runs itself.
func flagSettingsErrors(v string) (*settings.FileStatus, []settings.ValidationError) {
	v = strings.TrimSpace(v)
	name, data := "$"+config.EnvSettings, []byte(v)
	if !strings.HasPrefix(v, "{") { // config.LoadRuntime's rule
		name = v
		b, err := os.ReadFile(v)
		if err != nil {
			return &settings.FileStatus{Scope: settings.ScopeFlag, Path: v}, nil
		}
		data = b
	}
	f := settings.Parse(settings.ScopeFlag, name, data)
	fs := &settings.FileStatus{Scope: settings.ScopeFlag, Path: name, Exists: true, Loaded: !f.Rejected}
	if f.Rejected {
		fs.Skipped = "invalid"
	}
	errs := (&settings.Snapshot{Diagnostics: f.Diagnostics}).ValidationErrors()
	for _, e := range errs {
		if e.Severity == "fatal" {
			fs.Fatal++
		} else {
			fs.Warnings++
		}
	}
	return fs, errs
}
