package ide

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// A proposed edit shown in the editor (Claude Code 2.1.337, bundle near
// byte 163352727):
//
//   - while the permission prompt of an Edit or Write waits, the editor
//     is asked to show the change: tool openDiff {old_file_path,
//     new_file_path (the same path), new_file_contents (the whole file
//     as the edit would leave it), tab_name};
//   - the call answers when the person decides in the editor:
//     [FILE_SAVED, <text>] (accepted, with the text as they left it),
//     [TAB_CLOSED] (accepted as proposed) or [DIFF_REJECTED] (refused);
//   - the tab is closed (close_tab {tab_name}) when the prompt is
//     answered, in the editor or in the terminal; every diff tab is
//     closed when a prompt starts (closeAllDiffTabs);
//   - the tab is named "✻ [Claude Code] <file> (<6 characters>) ⧉";
//   - in WSL, with the editor running in Windows, the path is given as
//     Windows sees it (wslpath -w).

// DiffOutcome is how the person answered a diff in the editor.
type DiffOutcome int

const (
	// DiffSaved: accepted, with the text of the answer.
	DiffSaved DiffOutcome = iota + 1
	// DiffClosed: the tab was closed, which accepts the change as
	// proposed.
	DiffClosed
	// DiffRejected: refused.
	DiffRejected
)

// ErrNotAccepted is Claude Code's error for another answer.
var ErrNotAccepted = errors.New("Not accepted")

// DiffAnswer reads openDiff's answer.
func DiffAnswer(content []Content) (DiffOutcome, string, error) {
	if len(content) == 0 || content[0].Type != "text" {
		return 0, "", ErrNotAccepted
	}
	switch content[0].Text {
	case "FILE_SAVED":
		if len(content) > 1 {
			return DiffSaved, content[1].Text, nil
		}
	case "TAB_CLOSED":
		return DiffClosed, "", nil
	case "DIFF_REJECTED":
		return DiffRejected, "", nil
	}
	return 0, "", ErrNotAccepted
}

// TabName names the editor tab of a diff; id tells two diffs of a file
// apart (Claude Code: the first 6 characters of a random UUID).
func TabName(path, id string) string {
	if len(id) > 6 {
		id = id[:6]
	}
	return "✻ [Claude Code] " + filepath.Base(path) + " (" + id + ") ⧉"
}

// InWSL reports whether this process runs in WSL with a distribution
// name (Claude Code converts paths only then).
func InWSL() bool {
	if os.Getenv("WSL_DISTRO_NAME") == "" {
		return false
	}
	b, err := os.ReadFile("/proc/version")
	return err == nil && strings.Contains(strings.ToLower(string(b)), "microsoft")
}

// EditorPath is path as the editor sees it: the Windows path in WSL when
// the editor runs in Windows (wslpath -w; the path itself when that
// fails), else path.
func EditorPath(path string, editorInWindows bool) string {
	if !editorInWindows || !InWSL() {
		return path
	}
	out, err := exec.Command("wslpath", "-w", path).Output()
	if p := strings.TrimSpace(string(out)); err == nil && p != "" {
		return p
	}
	return path
}
