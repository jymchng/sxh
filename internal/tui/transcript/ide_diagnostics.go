package transcript

import (
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/ide"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The row of the editor's new problems (Claude Code 2.1.337's
// `diagnostics` attachment, bundle near byte 162206282): "Found N new
// diagnostic issue(s) in M file(s) (ctrl+o to expand)", the count in
// bold; in the detailed transcript each file ("<path> (file://):", the
// path in bold) with its problems, "  ✘ [Line 3:1] message [code]
// (source)". The daemon stores the problems in the state of its
// ide_diagnostics notice (an api_system item).

// IDEDiagnosticsKind is the notice kind of the editor's new problems.
const IDEDiagnosticsKind = "ide_diagnostics"

func init() { RegisterItemOverride(state.ItemAPISystem, renderIDEDiagnostics) }

func renderIDEDiagnostics(it *state.Item, c RenderCtx) ([]string, bool) {
	var v struct {
		Kind  string `json:"kind"`
		State string `json:"state"`
	}
	if json.Unmarshal(it.Content, &v) != nil || v.Kind != IDEDiagnosticsKind {
		return nil, false
	}
	var st struct {
		Files []ide.DiagFile `json:"files"`
	}
	if json.Unmarshal([]byte(v.State), &st) != nil {
		return nil, true
	}
	issues, files := 0, 0
	for _, f := range st.Files {
		if len(f.Diagnostics) > 0 {
			issues += len(f.Diagnostics)
			files++
		}
	}
	if issues == 0 {
		return nil, true
	}
	dim := c.O.Theme.Spec(theme.Subtle)
	bold := dim
	bold.Bold = true
	if !c.O.Detailed {
		issue, file := "issues", "files"
		if issues == 1 {
			issue = "issue"
		}
		if files == 1 {
			file = "file"
		}
		return fitLines([]sline{{
			span{text: "  Found ", sp: dim}, span{text: strconv.Itoa(issues), sp: bold},
			span{text: " new diagnostic " + issue + " in " + strconv.Itoa(files) + " " + file + " (ctrl+o to expand)", sp: dim},
		}}, c.W), true
	}
	var ls []sline
	cwd := ""
	if c.S != nil {
		cwd = c.S.Cwd()
	}
	for _, f := range st.Files {
		if len(f.Diagnostics) == 0 {
			continue
		}
		scheme, path := "file://", strings.TrimPrefix(f.URI, "file://")
		switch {
		case strings.HasPrefix(f.URI, "file://"):
		case strings.HasPrefix(f.URI, "_claude_fs_right:"):
			scheme, path = "claude_fs_right", strings.TrimPrefix(f.URI, "_claude_fs_right:")
		default:
			scheme, _, _ = strings.Cut(f.URI, ":")
		}
		if rel, err := filepath.Rel(cwd, path); cwd != "" && err == nil && !strings.HasPrefix(rel, "..") {
			path = rel
		}
		ls = append(ls, sline{span{text: "  " + term.Sanitize(path, term.Inline), sp: bold}, span{text: " (" + term.Sanitize(scheme, term.Inline) + "):", sp: dim}})
		for _, d := range f.Diagnostics {
			for _, l := range strings.Split(d.Line(), "\n") {
				ls = append(ls, sline{span{text: "  " + term.Sanitize(l, term.Inline), sp: dim}})
			}
		}
	}
	return fitLines(ls, c.W), true
}
