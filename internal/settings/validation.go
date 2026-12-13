package settings

import (
	"os"
	"sort"
	"strconv"
	"strings"
)

// The validation state of the settings files, as Claude Code 2.1.337
// reports it: the "Settings Error" dialog of an interactive start, the
// "Invalid settings" section of its doctor, and the list -p ignores
// silently (docs/config.md, "Validation"). The daemon serves it in
// settings.get (validation_errors); `sxh doctor` builds it without a
// daemon with Check.

// FileStatus is one settings file of a report.
type FileStatus struct {
	Scope Scope  `json:"scope"`
	Path  string `json:"path"`
	// Exists is false for a missing file (not a problem). Loaded says
	// whether its values take part in the merge; Skipped says why not
	// ("invalid": a schema error or invalid JSON skips the whole file;
	// "untrusted workspace"; "excluded by setting sources").
	Exists  bool   `json:"exists"`
	Loaded  bool   `json:"loaded"`
	Skipped string `json:"skipped,omitempty"`
	// Fatal and Warnings count the file's validation errors of each
	// severity.
	Fatal    int `json:"fatal"`
	Warnings int `json:"warnings"`
	// KeptLastValid: the file became invalid while the daemon ran; its
	// last valid version stays in effect until it is fixed.
	KeptLastValid bool `json:"kept_last_valid,omitempty"`
}

// Report is the validation state of the settings a session (or the
// daemon) reads.
type Report struct {
	// Files are the settings files, highest precedence first.
	Files []FileStatus `json:"files"`
	// Errors is Claude Code's error list, in its order (lowest source
	// first; within a file, skipped rules before schema errors): what
	// the Settings Error dialog and doctor show.
	Errors []ValidationError `json:"errors"`
	// Notes are sxh's own remarks: keys a source may not set, lenient
	// keys treated as unset, env variables a project may not set.
	Notes []Diagnostic `json:"notes"`
}

// OK reports whether the report has no validation error.
func (r Report) OK() bool { return len(r.Errors) == 0 }

// Fatal reports whether a file is skipped because of its errors.
func (r Report) Fatal() bool {
	for _, e := range r.Errors {
		if e.Severity == "fatal" {
			return true
		}
	}
	return false
}

// sourceRank orders scopes lowest first, as Claude Code lists its
// sources.
func sourceRank(sc Scope) int {
	switch sc {
	case ScopeGlobal:
		return 0
	case ScopeSystem:
		return 1
	case ScopePlugin:
		return 2
	case ScopeUser:
		return 3
	case ScopeProject:
		return 4
	case ScopeLocal:
		return 5
	case ScopeProfile:
		return 6
	case ScopeFlag:
		return 7
	case ScopeManaged:
		return 8
	}
	return 9
}

// Report builds the validation report of a snapshot.
func (s *Snapshot) Report() Report {
	r := Report{Files: []FileStatus{}, Errors: []ValidationError{}, Notes: []Diagnostic{}}
	if s == nil {
		return r
	}
	for _, f := range s.Files {
		if f.File == nil || f.Scope == ScopeGlobal {
			continue
		}
		fs := FileStatus{Scope: f.Scope, Path: f.Path, Exists: f.Exists, Loaded: f.Loaded, Skipped: f.Skipped}
		for _, d := range f.Diagnostics {
			if d.Kind != KindValidation {
				continue
			}
			if d.Severity == SeverityError {
				fs.Fatal++
			} else {
				fs.Warnings++
			}
			fs.KeptLastValid = fs.KeptLastValid || d.KeptLastValid
		}
		r.Files = append(r.Files, fs)
	}
	errs := s.ValidationErrors()
	order := map[string]int{}
	for i, f := range s.Files {
		if f.File != nil {
			order[f.Path] = i
		}
	}
	sort.SliceStable(errs, func(i, j int) bool {
		a, b := errs[i], errs[j]
		if ra, rb := sourceRank(a.Scope), sourceRank(b.Scope); ra != rb {
			return ra < rb
		}
		if a.File != b.File {
			return order[a.File] > order[b.File]
		}
		return a.Severity == "warning" && b.Severity == "fatal"
	})
	r.Errors = append(r.Errors, errs...)
	for _, d := range s.Diagnostics {
		if d.Kind != KindValidation {
			r.Notes = append(r.Notes, d)
		}
	}
	return r
}

// CheckOptions selects the files Check reads.
type CheckOptions struct {
	// Paths are the user and managed files (ResolvePaths); Workspace the
	// project whose .sxh files are read when Trusted.
	Paths     Paths
	Workspace string
	Trusted   bool
	// Sources limits the user, project and local files
	// (--setting-sources, ParseSources); Inline is --settings as JSON
	// text.
	Sources string
	Inline  string
	// Home resolves `~/` in permission rules (default: the current
	// account's home directory).
	Home string
}

// Check reads and validates the settings files without a daemon (sxh
// doctor) and returns their report.
func Check(o CheckOptions) Report {
	home := o.Home
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	st := NewStore(o.Paths, nil, home)
	return st.SnapshotFor(Request{Workspace: o.Workspace, Trusted: o.Trusted, Sources: o.Sources, Inline: o.Inline}).Report()
}

// DoctorLines are the lines of Claude Code's doctor section "Invalid
// settings" (without its title): "- <file> › <path>: <message>", an
// indented "Suggested fix: …" line, and "- <file>: <message>" for a
// file that is not JSON.
func DoctorLines(errs []ValidationError) []string {
	var out []string
	for _, e := range errs {
		if e.Path == "" {
			out = append(out, "- "+e.File+": "+e.Message)
		} else {
			out = append(out, "- "+e.File+" › "+e.Path+": "+e.Message)
		}
		if e.Suggestion != "" {
			out = append(out, "  Suggested fix: "+e.Suggestion)
		}
	}
	return out
}

// DialogFile is one file of the Settings Error dialog: its path and its
// problems, sorted by path, as "key: message" (a file that is not JSON
// has one line, "Invalid or malformed JSON (line N, column M)").
type DialogFile struct {
	File  string   `json:"file"`
	Lines []string `json:"lines"`
}

// DialogHint is a suggestion the dialog prints once below the files,
// with the page it points to.
type DialogHint struct {
	Suggestion string `json:"suggestion"`
	DocLink    string `json:"doc_link,omitempty"`
}

// DialogFooter is the last line of the Settings Error dialog.
const DialogFooter = "Files with errors are skipped entirely, not just the invalid settings."

// Dialog groups the errors as the Settings Error dialog of Claude Code
// shows them: files sorted by path, each with its problems sorted by key,
// then the distinct suggestions.
func Dialog(errs []ValidationError) ([]DialogFile, []DialogHint) {
	byFile := map[string][]ValidationError{}
	for _, e := range errs {
		byFile[e.File] = append(byFile[e.File], e)
	}
	names := make([]string, 0, len(byFile))
	for f := range byFile {
		names = append(names, f)
	}
	sort.Strings(names)
	var files []DialogFile
	var hints []DialogHint
	seen := map[string]bool{}
	for _, name := range names {
		list := byFile[name]
		sort.SliceStable(list, func(i, j int) bool { return list[i].Path < list[j].Path })
		df := DialogFile{File: name}
		for _, e := range list {
			line := e.Message
			if e.Path != "" {
				line = e.Path + ": " + e.Message
			} else if e.Line > 0 && !strings.Contains(line, "(line ") {
				line += " (line " + strconv.Itoa(e.Line) + ", column " + strconv.Itoa(e.Column) + ")"
			}
			df.Lines = append(df.Lines, line)
			if e.Suggestion != "" && !seen[e.Suggestion] {
				seen[e.Suggestion] = true
				hints = append(hints, DialogHint{Suggestion: e.Suggestion, DocLink: e.DocLink})
			}
		}
		files = append(files, df)
	}
	return files, hints
}
