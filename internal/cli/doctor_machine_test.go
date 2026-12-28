package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/sxhhome"
)

// doctorOut runs doctor in dir with the given settings files.
func doctorOut(t *testing.T, dir string, files map[string]string) string {
	t.Helper()
	old := doctorSettingsView
	t.Cleanup(func() { doctorSettingsView = old })
	doctorSettingsView = func(context.Context, string) (*doctorView, error) {
		v := &doctorView{}
		for _, scope := range []string{"managed", "local", "project", "user"} {
			if p, ok := files[scope]; ok {
				v.Files = append(v.Files, struct {
					Scope    string `json:"scope"`
					Path     string `json:"path"`
					Exists   bool   `json:"exists"`
					Loaded   bool   `json:"loaded"`
					Skipped  string `json:"skipped"`
					Fatal    int    `json:"fatal"`
					Warnings int    `json:"warnings"`
				}{Scope: scope, Path: p, Exists: true, Loaded: true})
			}
		}
		return v, nil
	}
	t.Chdir(dir)
	var out bytes.Buffer
	doctor(context.Background(), &out)
	return out.String()
}

func trust(t *testing.T, dir string) {
	t.Helper()
	doc, _ := json.Marshal(map[string]any{"projects": map[string]any{dir: map[string]any{"hasTrustDialogAccepted": true}}})
	if err := os.WriteFile(sxhhome.GlobalFile(), doc, 0o600); err != nil {
		t.Fatal(err)
	}
}

// D352-08: doctor's "This machine" section times the shell's start in
// a trusted folder only, takes the fastest of three runs, and gives
// the Fix from 500 ms (Claude Code 2.1.353, live).
func TestDoctorMachineSection(t *testing.T) {
	keysHome(t)
	dir := realOrSelf(t.TempDir())
	oldShell, oldTime, oldOS := doctorShell, doctorTimeShell, doctorGOOS
	t.Cleanup(func() { doctorShell, doctorTimeShell, doctorGOOS = oldShell, oldTime, oldOS })
	doctorGOOS = "linux"
	doctorShell = func() string { return "/usr/bin/bash" }
	var times []time.Duration
	runs := 0
	doctorTimeShell = func(context.Context, string) (time.Duration, error) {
		d := times[runs%len(times)]
		runs++
		return d, nil
	}

	got := doctorOut(t, dir, nil)
	if want := "\nThis machine\n- Shell start: not timed. To time it, run sxh doctor in a project folder you've trusted\n\n"; !strings.Contains(got, want) {
		t.Errorf("untrusted folder: doctor lacks %q:\n%s", want, got)
	}
	if runs != 0 {
		t.Errorf("the shell was started %d times in an untrusted folder", runs)
	}

	trust(t, dir)
	times = []time.Duration{40 * time.Millisecond, 3 * time.Millisecond, 499 * time.Millisecond}
	got = doctorOut(t, dir, nil)
	if want := "\nThis machine\n- Shell start, without startup files: 3 ms (fastest of 3 runs of /usr/bin/bash --version)\n\n"; !strings.Contains(got, want) {
		t.Errorf("fast shell: doctor lacks %q:\n%s", want, got)
	}
	if runs != 3 {
		t.Errorf("the shell was started %d times, want 3", runs)
	}

	runs, times = 0, []time.Duration{499 * time.Millisecond}
	if got = doctorOut(t, dir, nil); strings.Contains(got, "normally takes") {
		t.Errorf("499 ms has the slow note:\n%s", got)
	}
	runs, times = 0, []time.Duration{900 * time.Millisecond, 507 * time.Millisecond, 700 * time.Millisecond}
	got = doctorOut(t, dir, nil)
	if want := "- Shell start, without startup files: 507 ms (fastest of 3 runs of /usr/bin/bash --version)\n" +
		"  That command normally takes under 150 ms. Slow starts delay the commands and hooks that sxh runs.\n" +
		"  Fix: Check again when this machine is idle. If the command is still slow, show this to your IT team. A common cause is security software that scans every new process.\n\n"; !strings.Contains(got, want) {
		t.Errorf("slow shell: doctor lacks %q:\n%s", want, got)
	}

	// macOS: the memory of fseventsd, read from top.
	oldTop := doctorTop
	t.Cleanup(func() { doctorTop = oldTop })
	doctorGOOS = "darwin"
	runs, times = 0, []time.Duration{time.Millisecond}
	doctorTop = func(context.Context) (string, error) {
		return "Processes: 400 total\n\nCOMMAND  MEM\nkernel_task 90M\nfseventsd    812M\n", nil
	}
	got = doctorOut(t, dir, nil)
	if want := "--version)\n- Memory used by macOS's file-watching service (fseventsd): 812 MB\n\n"; !strings.Contains(got, want) {
		t.Errorf("macOS: doctor lacks %q:\n%s", want, got)
	}
	doctorTop = func(context.Context) (string, error) { return "fseventsd  3G+\n", nil }
	got = doctorOut(t, dir, nil)
	if want := "(fseventsd): 3 GB\n  Fix: Restart this Mac. Or run `sudo killall fseventsd` to restart only that service, then restart your open sxh sessions so they still detect changes to your settings.\n"; !strings.Contains(got, want) {
		t.Errorf("macOS, much memory: doctor lacks %q:\n%s", want, got)
	}
	doctorTop = func(context.Context) (string, error) { return "", errors.New("no top") }
	if got = doctorOut(t, dir, nil); strings.Contains(got, "fseventsd") {
		t.Errorf("no top output, yet:\n%s", got)
	}
}

// D353-09: doctor names sandbox paths spelled for Windows in the
// user's own settings while the sandbox is on, list by list, and a
// sandbox.enabled: true that managed settings turn off (Claude Code
// 2.1.353, live: docs/cc-parity/captures/cc-2.1.353/doctor-machine/).
func TestDoctorSandboxWarnings(t *testing.T) {
	keysHome(t)
	oldOS := doctorGOOS
	t.Cleanup(func() { doctorGOOS = oldOS })
	doctorGOOS = "linux"
	dir := t.TempDir()
	write := func(name, body string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	const fix = "\n  Fix: Here each is read as a relative path, so a deny protects nothing and an allow opens nothing, and on Linux a write deny can leave an empty folder of that name while a command runs. To cover this computer too, add the path as it is spelled here to the same list. A list that holds a path spelled for this computer is taken as shared across systems and is not named here.\n"
	user := write("user.json", `{"sandbox":{"enabled":true,"filesystem":{"allowWrite":["C:\\Users\\me\\out","\\\\srv\\share"],"denyRead":["D:/secret","E:"],"denyWrite":["rel/dir","F:\\x","C:rel","1:/x","a\\b"],"allowRead":["G:/y","%USERPROFILE%\\z"]}}}`)
	local := write("local.json", `{"sandbox":{"filesystem":{"denyRead":["H:/loc"],"allowWrite":["J:/shared","//c/tools"]}}}`)
	project := write("project.json", `{"sandbox":{"filesystem":{"denyRead":["I:/proj"]}}}`)
	got := doctorOut(t, dir, map[string]string{"user": user, "local": local, "project": project})
	want := "- Sandbox paths written for Windows name no folder on this computer: D:/secret (sandbox.filesystem.denyRead, user settings), E: (sandbox.filesystem.denyRead, user settings), F:\\x (sandbox.filesystem.denyWrite, user settings), G:/y (sandbox.filesystem.allowRead, user settings), %USERPROFILE%\\z (sandbox.filesystem.allowRead, user settings), C:\\Users\\me\\out (sandbox.filesystem.allowWrite, user settings), \\\\srv\\share (sandbox.filesystem.allowWrite, user settings), H:/loc (sandbox.filesystem.denyRead, project local settings)" + fix
	if !strings.Contains(got, want) {
		t.Errorf("doctor lacks %q:\n%s", want, got)
	}

	// A list with a path spelled for this computer is not named; with
	// the sandbox off nothing is.
	for _, body := range []string{
		`{"sandbox":{"enabled":true,"filesystem":{"denyRead":["D:/secret","/abs"]}}}`,
		`{"sandbox":{"enabled":true,"filesystem":{"denyRead":["D:/secret","~/x"]}}}`,
		`{"sandbox":{"filesystem":{"denyRead":["D:/secret"]}}}`,
		`{"sandbox":{"enabled":false,"filesystem":{"denyRead":["D:/secret"]}}}`,
	} {
		if got := doctorOut(t, dir, map[string]string{"user": write("user.json", body)}); strings.Contains(got, "Sandbox paths") {
			t.Errorf("%s: warned:\n%s", body, got)
		}
	}
	for _, alt := range []string{"~", "./x", "rel"} {
		body := `{"sandbox":{"enabled":true,"filesystem":{"denyRead":["D:/secret","` + alt + `"]}}}`
		got := doctorOut(t, dir, map[string]string{"user": write("user.json", body)})
		if want := "computer: D:/secret (sandbox.filesystem.denyRead, user settings)" + fix; !strings.Contains(got, want) {
			t.Errorf("%s: doctor lacks %q:\n%s", body, want, got)
		}
	}

	// Managed settings that turn the sandbox off.
	managed := write("managed.json", `{"sandbox":{"enabled":false}}`)
	user = write("user.json", `{"sandbox":{"enabled":true}}`)
	got = doctorOut(t, dir, map[string]string{"user": user, "managed": managed})
	want = "- Managed settings turn the sandbox off, so sandbox.enabled: true in user settings has no effect\n  Fix: Your admin can remove sandbox.enabled from managed settings, which leaves the choice to each person. Removing sandbox.enabled from your own settings stops this warning.\n"
	if !strings.Contains(got, want) {
		t.Errorf("doctor lacks %q:\n%s", want, got)
	}
	user = write("user.json", `{"sandbox":{"enabled":false}}`)
	if got = doctorOut(t, dir, map[string]string{"user": user, "managed": managed}); strings.Contains(got, "Managed settings turn") {
		t.Errorf("warned with the user's sandbox off:\n%s", got)
	}
}

// Claude Code 2.1.358's doctor says how the program was installed and
// whether it updates itself, and ends with where the fuller check is.
func TestDoctorUpdaterLines(t *testing.T) {
	prevG, prevU := autoUpdateGlobal, ReadUpdaterSettings
	t.Cleanup(func() { autoUpdateGlobal, ReadUpdaterSettings = prevG, prevU })
	for _, k := range []string{"DISABLE_UPDATES", "DISABLE_AUTOUPDATER", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"} {
		t.Setenv(k, "")
	}
	autoUpdateGlobal = func() *sxhhome.Global { return nil }
	ReadUpdaterSettings = func(context.Context, string) (*UpdaterSettings, error) { return nil, errors.New("none") }
	// A test build carries no release commit: a development build.
	if got := strings.Join(updaterLines(context.Background()), "\n"); got != "Config install method: unknown\nAuto-updates: disabled (development build)\nAuto-update channel: latest" {
		t.Fatalf("no global file:\n%s", got)
	}
	g := &sxhhome.Global{}
	g.SetRaw(sxhhome.KeyInstallMethod, json.RawMessage(`"native"`))
	autoUpdateGlobal = func() *sxhhome.Global { return g }
	ReadUpdaterSettings = func(context.Context, string) (*UpdaterSettings, error) {
		return &UpdaterSettings{AutoUpdatesChannel: "stable"}, nil
	}
	t.Setenv("DISABLE_AUTOUPDATER", "1")
	if got := strings.Join(updaterLines(context.Background()), "\n"); got != "Config install method: native\nAuto-updates: disabled (set by env: DISABLE_AUTOUPDATER)\nAuto-update channel: stable" {
		t.Fatalf("native, stable:\n%s", got)
	}

	old := doctorSettingsView
	t.Cleanup(func() { doctorSettingsView = old })
	doctorSettingsView = func(context.Context, string) (*doctorView, error) { return &doctorView{}, nil }
	t.Setenv(sxhhome.EnvDir, t.TempDir())
	var out bytes.Buffer
	doctor(context.Background(), &out)
	if !strings.Contains(out.String(), "\nPath: ") || !strings.Contains(out.String(), "\nConfig install method: native\nAuto-updates: disabled (set by env: DISABLE_AUTOUPDATER)\nAuto-update channel: stable\n") ||
		!strings.HasSuffix(out.String(), "\n\nFor a full setup checkup that can also fix issues, run /doctor in an sxh session on this machine.\n") {
		t.Fatalf("doctor:\n%s", out.String())
	}
}
