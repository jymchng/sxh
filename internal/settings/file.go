package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/config"
)

// Diagnostic severities.
const (
	SeverityError   = "error"
	SeverityWarning = "warning"
)

// Diagnostic kinds.
const (
	// KindValidation: a problem Claude Code reports too, in its Settings
	// Error dialog and in the "Invalid settings" list of its doctor: a
	// schema error (the file is skipped entirely), invalid JSON, or a
	// permission rule that was skipped.
	KindValidation = "validation"
	// KindNote: sxh's own remark: a key ignored in this source, a
	// lenient key that was unset, an env variable a project may not set.
	KindNote = "note"
)

// Diagnostic is one problem found in a settings file.
type Diagnostic struct {
	Scope Scope  `json:"scope"`
	File  string `json:"file"`
	// Line and Column are 1-based; 0 when the problem has no position
	// (an unreadable file).
	Line   int `json:"line,omitempty"`
	Column int `json:"column,omitempty"`
	// Key is the dotted path the problem is about, as Claude Code writes
	// it ("permissions.allow", "hooks.PreToolUse.0"); empty for a syntax
	// error.
	Key      string `json:"key,omitempty"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	// Kind is KindValidation or KindNote.
	Kind string `json:"kind"`
	// Suggestion is Claude Code's "Suggested fix" for the problem and
	// DocLink the page it points to; Expected and InvalidValue what the
	// schema wanted and what it found.
	Suggestion   string `json:"suggestion,omitempty"`
	DocLink      string `json:"doc_link,omitempty"`
	Expected     string `json:"expected,omitempty"`
	InvalidValue any    `json:"invalid_value,omitempty"`
	// KeptLastValid: the file changed while the daemon ran and the new
	// version is skipped; the last valid version stays in effect until
	// the file is fixed (sxh's daemon outlives one edit; a Claude Code
	// process reads the file again at its next start).
	KeptLastValid bool `json:"kept_last_valid,omitempty"`
	// StatusOnly marks a problem that belongs in the status report only
	// (Claude Code's statusOnly): a note about a value that was dropped
	// or adjusted, not an invalid file.
	StatusOnly bool `json:"status_only,omitempty"`
}

func (d Diagnostic) String() string {
	loc := d.File
	if d.Line > 0 {
		loc += ":" + strconv.Itoa(d.Line) + ":" + strconv.Itoa(d.Column)
	}
	if d.Key != "" {
		return fmt.Sprintf("%s: %s: %s", loc, d.Key, d.Message)
	}
	return fmt.Sprintf("%s: %s", loc, d.Message)
}

// ValidationError is one entry of Claude Code's settings error list, the
// data of its "Settings Error" dialog and of the "Invalid settings"
// section of its doctor (docs/protocol/settings.md).
type ValidationError struct {
	// File is the settings file; Path the dotted path of the value
	// ("" for a file that is not JSON).
	File string `json:"file"`
	Path string `json:"path"`
	// Message is Claude Code's text ("Expected number, but received
	// string").
	Message string `json:"message"`
	// Severity is "fatal" (the file is skipped entirely) or "warning"
	// (only the named value was dropped).
	Severity     string `json:"severity"`
	Suggestion   string `json:"suggestion,omitempty"`
	DocLink      string `json:"doc_link,omitempty"`
	Expected     string `json:"expected,omitempty"`
	InvalidValue any    `json:"invalid_value,omitempty"`
	Line         int    `json:"line,omitempty"`
	Column       int    `json:"column,omitempty"`
	Scope        Scope  `json:"scope"`
}

// File is one settings file as loaded.
type File struct {
	Scope Scope
	Path  string
	// Exists is false for a missing file (which is not a problem).
	Exists bool
	// Values holds the value of every key the file sets: string, bool,
	// int64, float64, []string, map[string]string or json.RawMessage by
	// key name ("permissions.allow", "statusLine", "statusLine.command").
	// Empty for a rejected file.
	Values map[string]any
	// Tree is the file's content as merged: validated, without the keys
	// the file's source may not set. Nil for a rejected file.
	Tree map[string]any
	// Rejected: the file has a validation error or is not JSON, so it is
	// skipped entirely, as in Claude Code. Invalid names the keys with
	// errors. Stale lists the keys that still carry the values of the
	// last valid version of the file (hot reload).
	Rejected bool
	Invalid  map[string]bool
	Stale    map[string]bool
	// SyntaxError reports that the file is not a JSON object.
	SyntaxError bool
	Diagnostics []Diagnostic
	// Profile is the profile name of a ScopeProfile file, ProfileScope
	// where it lives (ScopeUser or ScopeProject) and Description its
	// "description" key.
	Profile      string
	ProfileScope Scope
	Description  string

	data []byte
}

// HasErrors reports whether the file has error diagnostics.
func (f *File) HasErrors() bool {
	for _, d := range f.Diagnostics {
		if d.Severity == SeverityError {
			return true
		}
	}
	return false
}

// position converts a byte offset into a 1-based line and column.
func position(data []byte, off int64) (line, col int) {
	if off < 0 {
		off = 0
	}
	if off > int64(len(data)) {
		off = int64(len(data))
	}
	line, col = 1, 1
	for _, c := range data[:off] {
		if c == '\n' {
			line++
			col = 1
		} else {
			col++
		}
	}
	return line, col
}

// locate records the byte offset of every value of a JSON document by
// dotted path ("permissions.allow", "permissions.allow[2]", "env.FOO").
func locate(data []byte) map[string]int64 {
	out := map[string]int64{}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	skip := func() int64 {
		off := dec.InputOffset()
		for off < int64(len(data)) && strings.IndexByte(" \t\r\n,:", data[off]) >= 0 {
			off++
		}
		return off
	}
	var walk func(path string, depth int) error
	walk = func(path string, depth int) error {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		d, ok := tok.(json.Delim)
		if !ok {
			return nil
		}
		switch d {
		case '{':
			for dec.More() {
				keyOff := skip()
				kt, err := dec.Token()
				if err != nil {
					return err
				}
				name, _ := kt.(string)
				p := name
				if path != "" {
					p = path + "." + name
				}
				out[p] = keyOff
				if err := walk(p, depth+1); err != nil {
					return err
				}
			}
		case '[':
			for i := 0; dec.More(); i++ {
				p := path + "[" + strconv.Itoa(i) + "]"
				out[p] = skip()
				if err := walk(p, depth+1); err != nil {
					return err
				}
			}
		}
		_, err = dec.Token() // closing delimiter
		return err
	}
	_ = walk("", 0)
	return out
}

// Parse reads the bytes of one settings file. It never fails: problems
// are diagnostics. A file with a validation error is rejected as a
// whole (Rejected, no Values), as Claude Code skips it.
func Parse(scope Scope, path string, data []byte) *File {
	return parseAs(scope, scope, path, data)
}

// suggestionFor returns Claude Code's suggested fix and documentation
// page for a validation issue.
func suggestionFor(i issue) (string, string) {
	const docs = "https://code.claude.com/docs/en"
	typeErr := strings.HasPrefix(i.message, "Expected ")
	switch {
	case i.path == KeyDefaultMode:
		return `Valid modes: "acceptEdits" (auto-accept file edits), "plan" (analysis only), "bypassPermissions" (auto-accept all), or "default" (standard behavior)`, docs + "/iam#permission-modes"
	case i.path == KeyAPIKeyHelper && typeErr:
		return `Provide a shell command that outputs your API key to stdout. The script should output only the API key. Example: "/bin/generate_temp_api_key.sh"`, ""
	case i.path == KeyCleanupDays && strings.HasPrefix(i.message, "Number must be"):
		return `cleanupPeriodDays must be at least 1. To keep transcripts for a long time, set a large number (e.g. 3650 for ~10 years). To disable transcript writes entirely, remove this setting and use the --no-session-persistence CLI flag or the SDK persistSession:false option instead. (0 is rejected because it previously silently disabled all transcript writes, which users setting it to mean "never clean up" did not expect.)`, ""
	case strings.HasPrefix(i.path, KeyEnv+".") && typeErr:
		return `Environment variables must be strings. Wrap numbers and booleans in quotes. Example: "DEBUG": "true", "PORT": "3000"`, docs + "/settings#environment-variables"
	case (i.path == KeyAllow || i.path == KeyDeny || i.path == KeyAsk) && typeErr:
		return `Permission rules must be in an array. Format: ["Tool(specifier)"]. Examples: ["Bash(npm run build)", "Edit(docs/**)", "Read(~/.zshrc)"]. Use * for wildcards.`, docs + "/iam#configuring-permissions"
	case i.path == KeyAdditionalDir && typeErr:
		return `Must be an array of directory paths. Example: ["~/projects", "/tmp/workspace"]. You can also use --add-dir flag or /add-dir command`, docs + "/iam#working-directories"
	case i.path == KeyCoAuthoredBy && typeErr:
		return `Use true or false without quotes. Example: "includeCoAuthoredBy": true`, ""
	}
	return "", ""
}

// parseAs parses a file of the given scope whose values are honoured as
// those of scope "as" (a project profile is restricted like the project
// scope, a user profile like the user scope).
func parseAs(scope, as Scope, path string, data []byte) *File {
	compile()
	f := &File{Scope: scope, Path: path, Exists: true, Values: map[string]any{}, Invalid: map[string]bool{}, Stale: map[string]bool{}, data: data}
	if len(bytes.TrimSpace(data)) == 0 {
		f.Tree = map[string]any{}
		return f // an empty file is an empty object
	}
	var offsets map[string]int64
	diag := func(d Diagnostic, loc string, off int64) {
		d.Scope, d.File = scope, path
		if off < 0 {
			if o, ok := offsets[loc]; ok {
				off = o
			} else {
				off = 0
			}
		}
		d.Line, d.Column = position(data, off)
		f.Diagnostics = append(f.Diagnostics, d)
	}
	doc, err := decodeJSON(data)
	if err != nil {
		f.SyntaxError, f.Rejected = true, true
		off := int64(0)
		var se *json.SyntaxError
		switch {
		case errors.As(err, &se):
			off = se.Offset - 1
		case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
			off = int64(len(data))
		}
		if off < 0 {
			off = 0
		}
		diag(Diagnostic{Severity: SeverityError, Kind: KindValidation, Message: "Invalid or malformed JSON"}, "", off)
		return f
	}
	top, ok := doc.(map[string]any)
	if !ok {
		f.SyntaxError, f.Rejected = true, true
		msg := "Invalid or malformed JSON"
		if doc != nil {
			msg = "Expected object, but received " + jsType(doc)
		}
		diag(Diagnostic{Severity: SeverityError, Kind: KindValidation, Message: msg, Expected: "object", InvalidValue: jsType(doc)}, "", 0)
		return f
	}
	offsets = locate(data)
	if scope == ScopeProfile {
		if d, has := top["description"]; has {
			if s, isStr := d.(string); isStr && len(s) <= 512 {
				f.Description = s
			} else {
				diag(Diagnostic{Key: "description", Severity: SeverityError, Kind: KindValidation,
					Message: "must be a string of at most 512 characters"}, "description", -1)
				f.Rejected = true
				f.Invalid["description"] = true
			}
			delete(top, "description")
		}
	}
	// "manual" is Claude Code's other name of the default mode.
	if perms, isObj := top["permissions"].(map[string]any); isObj && perms["defaultMode"] == "manual" {
		perms["defaultMode"] = "default"
	}
	// The managed settings are read value by value: an invalid value
	// restricts, or is ignored alone, instead of skipping the file
	// (config.RepairManagedSandbox for the "sandbox" object).
	if scope == ScopeManaged {
		repairs, failClosed := config.RepairManagedSandbox(top)
		for _, r := range repairs {
			diag(Diagnostic{Key: r.Path, Severity: SeverityWarning, Kind: KindValidation, Message: r.Message}, r.Path, -1)
		}
		if failClosed {
			diag(Diagnostic{Severity: SeverityWarning, Kind: KindValidation, Message: config.SandboxFailClosedNote}, KeySandbox, -1)
		}
		// So is the rest of a managed file (managed_tolerant.go).
		for _, n := range tolerateManaged(top) {
			diag(Diagnostic{Key: n.path, Severity: SeverityWarning, Kind: KindValidation, Message: n.message}, n.path, -1)
		}
	}
	// An entry of sandbox.filesystem.ask or deny that cannot be read closes its
	// path instead of skipping the file.
	for _, r := range config.RepairSandboxAsk(top) {
		diag(Diagnostic{Key: r.Path, Severity: SeverityWarning, Kind: KindValidation, Message: r.Message}, r.Path, -1)
	}
	c := &vctx{}
	clean, _ := root.validate(top, "", "", c)
	tree, _ := clean.(map[string]any)
	for _, i := range c.issues {
		d := Diagnostic{Key: i.path, Message: i.message, Expected: i.expected, InvalidValue: i.invalid}
		switch {
		case i.note:
			d.Severity, d.Kind = SeverityWarning, KindNote
		case i.warning:
			d.Severity, d.Kind = SeverityWarning, KindValidation
		default:
			d.Severity, d.Kind = SeverityError, KindValidation
			d.Suggestion, d.DocLink = suggestionFor(i)
			f.Rejected = true
			f.Invalid[invalidKeyOf(i.path)] = true
		}
		diag(d, i.loc, -1)
	}
	if f.Rejected || tree == nil {
		f.Rejected = true
		return f
	}
	note := func(key, msg string) {
		diag(Diagnostic{Key: key, Severity: SeverityWarning, Kind: KindNote, Message: msg, StatusOnly: true}, key, -1)
	}
	// Keys this source may not set are ignored, with a warning.
	for _, k := range entryKeys {
		v, has := lookupPath(tree, k.path())
		if !has {
			continue
		}
		if msg := sourceRestriction(k, scope, as, v); msg != "" {
			note(k.Name, msg)
			deletePath(tree, k.path())
		}
	}
	// env: invalid names, and the variables a project may not set.
	if env, isObj := tree[KeyEnv].(map[string]any); isObj {
		for _, name := range sortedKeys(env) {
			val, _ := env[name].(string)
			if why := envKeyProblem(name, val); why != "" {
				note(KeyEnv+"."+name, "Env key "+name+" from "+sourceLabel(scope)+" is ignored: "+why+".")
				delete(env, name)
				continue
			}
			if as == ScopeProject || as == ScopeLocal {
				if msg, refused := EnvRefused(name, val, projectFileLabel(scope, as, path)); refused {
					note(KeyEnv+"."+name, msg)
					delete(env, name)
				}
			}
		}
	}
	f.Tree = tree
	f.Values = valuesOf(tree)
	return f
}

// invalidKeyOf names the registered key a validation path belongs to:
// the longest registered prefix, else the top-level member.
func invalidKeyOf(path string) string {
	for p := path; p != ""; {
		if _, ok := keyIndex[p]; ok {
			return p
		}
		i := strings.LastIndexByte(p, '.')
		if i < 0 {
			break
		}
		p = p[:i]
	}
	head, _, _ := strings.Cut(path, ".")
	return head
}

// valuesOf lists the value of every key a tree sets.
func valuesOf(tree map[string]any) map[string]any {
	out := map[string]any{}
	for _, k := range entryKeys {
		if v, has := lookupPath(tree, k.path()); has {
			out[k.Name] = typedValue(k.Type, v)
		}
	}
	return out
}

// path is the key's name as path segments.
func (k *Key) path() []string {
	if k.segs == nil {
		return strings.Split(k.Name, ".")
	}
	return k.segs
}

// sourceLabel names a scope in messages.
func sourceLabel(scope Scope) string {
	switch scope {
	case ScopeFlag:
		// Claude Code's display names: "cli flag" for the command line's
		// settings, "project, gitignored" for the local file.
		return "cli flag"
	case ScopeLocal:
		return "project, gitignored"
	case ScopeProfile:
		return "profile settings"
	case ScopeSystem:
		return "daemon settings"
	case ScopeGlobal:
		return "global config"
	case ScopePlugin:
		return "plugin settings"
	}
	return string(scope) + " settings"
}

// projectFileLabel names a project or local file as Claude Code's
// messages do, relative to the workspace.
func projectFileLabel(scope, as Scope, path string) string {
	switch {
	case scope == ScopeProfile:
		return ProjectDir + "/profiles/" + filepath.Base(path)
	case as == ScopeLocal:
		return ProjectDir + "/" + LocalFileName
	}
	return ProjectDir + "/" + ProjectFile
}

// daemonLevel reports whether a key belongs to the daemon rather than to
// a session: sxh-daemon reads it from the user file, its own --settings
// and the managed file (docs/daemon-settings.md). "sandbox" is not one:
// a session reads it from every scope, as Claude Code does.
func daemonLevel(name string) bool {
	head, _, _ := strings.Cut(name, ".")
	switch head {
	case KeyProviders, KeyDaemon, KeyAPIKeyHelper, KeyCustomHeadersHelper:
		return true
	}
	return false
}

// sourceRestriction returns why a valid value is not honoured in a file
// of the given scope ("" when it is). as is the scope whose rules bind
// the file (parseAs).
func sourceRestriction(k *Key, scope, as Scope, v any) string {
	key := k.Name
	projectLike := as == ScopeProject || as == ScopeLocal
	if daemonLevel(key) {
		if scope == ScopeUser || scope == ScopeManaged || scope == ScopeSystem {
			return ""
		}
		if strings.Contains(key, ".") {
			return "" // reported once, for the top-level key
		}
		return `"` + key + `" is a daemon-level key: sxh-daemon reads it from the user settings, its own --settings and the managed settings only (docs/daemon-settings.md); it was ignored here.`
	}
	if key == KeyDefaultMode && v == "bypassPermissions" && projectLike {
		return "bypassPermissions as the default mode is only honoured in the user and managed scopes, user profiles and session settings (ignored here)"
	}
	if key == "enableArtifact" && v == true && projectLike {
		return `"enableArtifact": true is ignored in project and local settings: they can only turn Artifacts off.`
	}
	if key == "remoteMessageReceipts" && scope == ScopeFlag && v != "off" {
		return `"remoteMessageReceipts" is read from managed and user settings; session settings count only with "off" (ignored here).`
	}
	if key == KeyDefaultProf && scope == ScopeProfile {
		return `"defaultProfile" is read from the user and managed settings only; a profile cannot name one (ignored here).`
	}
	if k.Sources == 0 {
		return ""
	}
	have := sourceOf(as)
	if !projectLike {
		have |= sourceOf(scope)
	}
	if k.Sources&have != 0 {
		return ""
	}
	switch {
	case key == "autoMode":
		return "settings autoMode in " + sourceLabel(scope) + " ignored — only user/flag/managed settings may set classifier rules"
	case k.Sources == SourceManaged:
		return `"` + key + `" is only honored from managed settings and was ignored here.`
	}
	return `"` + key + `" is not read from ` + sourceLabel(scope) + ` and was ignored here (honored from ` + strings.Join(k.Sources.Names(), ", ") + ` settings).`
}

// Data returns the file's bytes as read (nil when missing or unreadable).
func (f *File) Data() []byte { return f.data }

// missingFile is the File of a path that does not exist.
func missingFile(scope Scope, path string) *File {
	return &File{Scope: scope, Path: path, Values: map[string]any{}, Tree: map[string]any{}, Invalid: map[string]bool{}, Stale: map[string]bool{}}
}

// unreadableFile is the File of a path that exists but cannot be read.
func unreadableFile(scope Scope, path string, err error) *File {
	f := missingFile(scope, path)
	f.Exists, f.SyntaxError, f.Rejected = true, true, true
	f.Diagnostics = []Diagnostic{{Scope: scope, File: path, Severity: SeverityError, Kind: KindValidation, Message: unreadableMessage(err)}}
	return f
}

func unreadableMessage(err error) string { return "cannot read the file: " + err.Error() }
