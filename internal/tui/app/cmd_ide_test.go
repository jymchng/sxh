package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	oldDirs, oldTerm, oldOpen := ideDirs, ideInTerminal, ideOpen
	ideDirs = func() []string { return []string{dir} }
	ideInTerminal = func() (bool, bool) { return inTerm, false }
	t.Cleanup(func() { ideDirs, ideInTerminal, ideOpen = oldDirs, oldTerm, oldOpen })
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
