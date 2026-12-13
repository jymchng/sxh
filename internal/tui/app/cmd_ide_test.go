package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/ide"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// ideFixture: one editor open on the workspace and one elsewhere.
func ideFixture(t *testing.T, inTerm bool) (*fixture, string) {
	t.Helper()
	dir := t.TempDir()
	f := cfgFixture(t, nil, withRecords(func(l *daemonlink.FakeLink) {
		l.Respond("mcp.restart", map[string]any{"name": "ide", "status": "connected"})
	}), append([]string{"mcp_dynamic_config", "session_configure"}, recFeatures...)...)
	ws := f.m.ideCwd()
	lock := func(port, name string, folders ...string) {
		b, _ := json.Marshal(map[string]any{"pid": os.Getpid(), "workspaceFolders": folders, "ideName": name, "transport": "ws", "authToken": "tok-" + port})
		if err := os.WriteFile(filepath.Join(dir, port+".lock"), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	lock("41001", "Visual Studio Code", ws)
	lock("41002", "Cursor", "/elsewhere/proj")
	oldDirs, oldTerm, oldOpen, oldRunning, oldInstall := ideDirs, ideInTerminal, ideOpen, ideRunning, ideInstall
	ideDirs = func() []string { return []string{dir} }
	ideInTerminal = func() (bool, bool) { return inTerm, false }
	ideRunning = func() []ide.Running { return nil }
	t.Cleanup(func() {
		ideDirs, ideInTerminal, ideOpen, ideRunning, ideInstall = oldDirs, oldTerm, oldOpen, oldRunning, oldInstall
	})
	return f, ws
}

func TestIDEConnect(t *testing.T) {
	f, _ := ideFixture(t, false)
	f.command("/ide")
	f.mustContain("Connect to an IDE", "Visual Studio Code", "None",
		"Only one sxh session can connect to VS Code at a time",
		"To connect automatically, use /config or the --ide flag",
		"Found 1 other running IDE not open in the current directory.",
		"Cursor: /elsewhere/proj")
	f.key("esc")
	wantRecord(t, f, "ide", "", "Kept IDE selection", "system", false)

	f.command("/ide")
	f.key("up") // the editor (the cursor starts on None)
	f.key("enter")
	f.mustContain("Connect to your IDE automatically?", "Yes, connect at startup", "No, connect with /ide")
	f.key("down")
	f.key("enter")
	wantRecord(t, f, "ide", "", "Connected to Visual Studio Code.", "", false)
	var p struct {
		Changes map[string]string `json:"changes"`
	}
	calls := f.link.CallsTo("session.configure")
	if len(calls) == 0 {
		t.Fatal("no session.configure")
	}
	raw, _ := json.Marshal(calls[len(calls)-1].Args)
	s := string(raw)
	if !strings.Contains(s, `ws://127.0.0.1:41001`) || !strings.Contains(s, `X-Claude-Code-Ide-Authorization`) || !strings.Contains(s, "tok-41001") {
		t.Fatalf("configure %s (%v)", s, p)
	}
	if !f.m.prefs.Bool(ideDialogShown, false) {
		t.Fatal("hasIdeAutoConnectDialogBeenShown not set")
	}

	// Connected: the ✓ is on the editor; None disconnects.
	f.m.s.Info().Config["mcp_config"] = `{"mcpServers":{"ide":{"type":"ws","url":"ws://127.0.0.1:41001"}}}`
	f.command("/ide")
	f.mustContain("Visual Studio Code ✔")
	f.key("down")
	f.key("enter")
	wantRecord(t, f, "ide", "", "Disconnected from Visual Studio Code.", "", false)
	calls = f.link.CallsTo("session.configure")
	if raw, _ := json.Marshal(calls[len(calls)-1].Args); !strings.Contains(string(raw), `"mcp_config":""`) {
		t.Fatalf("disconnect configure %s", raw)
	}
}

func TestIDEOpenAndEmpty(t *testing.T) {
	f, ws := ideFixture(t, true)
	var opened string
	ideOpen = func(name, dir string) bool { opened = name + " " + dir; return true }
	f.command("/ide open")
	f.mustContain("Open the project in an IDE", "Visual Studio Code")
	f.key("enter")
	wantRecord(t, f, "ide", "open", "Opened project in Visual Studio Code", "", false)
	if opened != "Visual Studio Code "+ws {
		t.Fatalf("opened %q", opened)
	}
	f.command("/ide open")
	f.key("esc")
	wantRecord(t, f, "ide", "open", "Exited without opening IDE", "system", false)

	ideDirs = func() []string { return []string{t.TempDir()} }
	f.command("/ide open")
	wantRecord(t, f, "ide", "open", "No IDEs with the sxh extension found.", "", false)
	f.command("/ide")
	f.mustContain("No available IDEs detected", "Make sure your IDE has the sxh extension installed and is running.")
}

func TestIDEAutoConnectOnAttach(t *testing.T) {
	f, _ := ideFixture(t, false)
	f.m.prefs = f.m.prefs.With(prefs.AutoConnectIDE, true)
	ideStateOf(f.m).autoTried = false
	f.run(f.m.ideAutoConnect(), 1)
	calls := f.link.CallsTo("session.configure")
	if len(calls) != 1 {
		t.Fatalf("configure calls %d", len(calls))
	}
	if raw, _ := json.Marshal(calls[0].Args); !strings.Contains(string(raw), "ws://127.0.0.1:41001") {
		t.Fatalf("auto-connect %s", raw)
	}
	f.run(f.m.ideAutoConnect(), 1)
	if len(f.link.CallsTo("session.configure")) != 1 {
		t.Fatal("auto-connect ran twice")
	}
}

// OWN-037 (knowledge 01:103): with no editor that has the extension,
// /ide sets it up in a running editor, as Claude Code 2.1.337 does; the
// editor's command is stubbed.
func TestIDEInstallExtension(t *testing.T) {
	f, _ := ideFixture(t, false)
	ideDirs = func() []string { return []string{t.TempDir()} }
	vscode := ide.Running{Key: "vscode", Name: "VS Code"}
	goland := ide.Running{Key: "goland", Name: "GoLand", JetBrains: true}
	var installed []string
	result, fail := ide.InstallResult{Installed: true}, error(nil)
	ideInstall = func(_ context.Context, key string) (ide.InstallResult, error) {
		installed = append(installed, key)
		return result, fail
	}
	yourself := "To install it yourself, see https://code.claude.com/docs/en/vs-code#install-the-extension"

	// One running editor: installed at once.
	ideRunning = func() []ide.Running { return []ide.Running{vscode} }
	f.command("/ide")
	wantRecord(t, f, "ide", "", "Installed the sxh extension in VS Code.", "", false)
	if strings.Join(installed, ",") != "vscode" {
		t.Fatalf("installed %v", installed)
	}
	if got := f.m.prefs.String(prefs.DiffTool); got != "auto" {
		t.Errorf("diffTool %q", got)
	}

	// It was there already: the window needs a reload.
	result = ide.InstallResult{Installed: true, PreviouslyInstalled: true}
	f.command("/ide")
	wantRecord(t, f, "ide", "", "The sxh extension is installed in VS Code. Reload the VS Code window (Developer: Reload Window), then run /ide again.", "", false)

	// The command failed.
	result, fail = ide.InstallResult{}, errors.New("The code command exited with status 1\nno network")
	f.command("/ide")
	wantRecord(t, f, "ide", "", "Couldn't install the sxh extension in VS Code:\nThe code command exited with status 1\nno network\n"+yourself, "", false)

	// Several: the picker; a JetBrains editor gets the Marketplace advice.
	fail = nil
	ideRunning = func() []ide.Running { return []ide.Running{vscode, goland} }
	f.command("/ide")
	f.mustContain("Set up sxh in an IDE", "VS Code", "GoLand")
	f.key("esc")
	wantRecord(t, f, "ide", "", "No IDE selected.", "system", false)
	f.command("/ide")
	f.key("down")
	f.key("enter")
	wantRecord(t, f, "ide", "", "Couldn't find the sxh plugin running in GoLand.\nIf it isn't installed, install it from the JetBrains Marketplace.\n"+
		"Then restart GoLand completely and run /ide again.\nInstallation guide: https://code.claude.com/docs/en/jetbrains#installation", "", false)

	// The setting off, or the variable: nothing is installed.
	installed = nil
	ideRunning = func() []ide.Running { return []ide.Running{vscode} }
	f.m.prefs = f.m.prefs.With(AutoInstallIDE, false)
	f.command("/ide")
	wantRecord(t, f, "ide", "", "Didn't install the sxh extension in VS Code because the autoInstallIdeExtension setting is off.\n"+yourself, "", false)
	f.m.prefs = f.m.prefs.With(AutoInstallIDE, true)
	t.Setenv("CLAUDE_CODE_IDE_SKIP_AUTO_INSTALL", "1")
	f.command("/ide")
	wantRecord(t, f, "ide", "", "Didn't install the sxh extension in VS Code because CLAUDE_CODE_IDE_SKIP_AUTO_INSTALL is set.\n"+yourself, "", false)
	if len(installed) != 0 {
		t.Fatalf("installed %v", installed)
	}

	// In an editor's terminal the picker's advice stands, nothing is set up.
	t.Setenv("CLAUDE_CODE_IDE_SKIP_AUTO_INSTALL", "")
	ideInTerminal = func() (bool, bool) { return true, false }
	f.command("/ide")
	f.mustContain("No available IDEs detected")
	if len(installed) != 0 {
		t.Fatalf("installed in an editor terminal: %v", installed)
	}
}
