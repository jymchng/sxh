package design

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/ccdefs"
)

// ToolName is Claude Code's name of the tool.
const ToolName = "DesignSync"

// descriptionEdits adapt Claude Code's description to the local store:
// no claude.ai login, no closing date, no moved projects.
var descriptionEdits = []string{
	"Read and update the user's claude.ai/design design-system projects through their claude.ai login (or, for sessions without one, a dedicated design authorization from /design-login).",
	"Read and update the user's design-system projects in sxh's local design store (a folder on this machine: <data_dir>/design, or the folder the designSync setting names).",
	"Standalone Claude Design (claude.ai/design) closes by December 14, 2026. Claude Design now lives in Claude. If the server refuses a call because standalone Claude Design or the project has closed or moved, give the user the server's message as written and stop, unless /design-sync's own text says how to go on. For a project that has moved or is moving, call `get_project` once first: if it returns a `notice`, give that in place of the server's message.\n\n",
	"",
	"Read methods (no permission prompt once design scopes are granted \u2014 the first call may prompt to add design-system access to the claude.ai login):",
	"Read methods (no permission prompt):",
	" For a design system that has moved or is moving to Claude it also returns `moveState` and a `notice`: an upload to it is refused, or reaches only the copy it left behind, so give the user the notice as written and stop, unless /design-sync's own text says how to go on. For one that has moved, `movedTo`, present only where claude.ai/design's record says the user can open it, is the link of its artifact in Claude. `movedToHeldBy`, present only where that record says so, is whose account the artifact is under: `you` (the user's), `owner` (the design system's owner's) or `someone_else` (another account in the design system's organization).",
	"",
	"claude.ai/design stores some files under a plainer name than they have on disk.",
	"The design store keeps some files under a plainer name than they have on disk.",
	"SECURITY: `get_file` returns content written by other org members.",
	"SECURITY: `get_file` returns content others may have written (a shared design folder).",
}

// Description is the tool's model-facing description.
func Description() string { return ccdefs.Description(ToolName, descriptionEdits...) }

// Schema is the tool's input schema (Claude Code's, unchanged).
func Schema() json.RawMessage { return ccdefs.Schema(ToolName) }

// Plan is a finalized plan.
type Plan struct {
	ProjectID string
	Writes    []string
	Deletes   []string
	LocalDir  string
	uploads   map[string]upload // stored name -> what an earlier call uploaded
}

type upload struct{ typed, source string }

// Plans holds a session's plans (Claude Code keeps them for the
// session).
type Plans struct {
	mu    sync.Mutex
	plans map[string]*Plan
}

// NewPlans returns an empty plan store.
func NewPlans() *Plans { return &Plans{plans: map[string]*Plan{}} }

var planIDRE = regexp.MustCompile(`^plan_[a-z0-9]{1,16}_[a-f0-9]{12}$`)

func planID(projectID string) string {
	t := regexp.MustCompile(`[^a-z0-9]`).ReplaceAllString(strings.ToLower(projectID), "")
	if len(t) > 16 {
		t = t[:16]
	}
	if t == "" {
		t = "anon"
	}
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "plan_" + t + "_" + hex.EncodeToString(b[:])
}

func (ps *Plans) get(id string) *Plan {
	if !planIDRE.MatchString(id) {
		return nil
	}
	ps.mu.Lock()
	defer ps.mu.Unlock()
	return ps.plans[id]
}

// Tool is Claude Code's DesignSync on a local Store.
type Tool struct {
	Store *Store
	// Cwd resolves localDir (the session's working directory).
	Cwd string
	// Allowed reports whether a local path may be read without asking
	// (the session's working directories).
	Allowed func(abs string) bool
	Plans   *Plans
}

// Definition implements tools.Tool.
func (t *Tool) Definition() tools.Definition {
	return tools.Definition{Name: ToolName, Description: Description(), InputSchema: Schema(), Effects: []tools.Effect{tools.EffectRead}}
}

// CallEffects implements tools.CallEffecter: finalize_plan and
// create_project ask (Claude Code's permission prompts); writes and
// deletes inside an approved plan do not.
func (t *Tool) CallEffects(input json.RawMessage) []tools.Effect {
	var in Input
	_ = json.Unmarshal(input, &in)
	if in.Method == "finalize_plan" || in.Method == "create_project" {
		return []tools.Effect{tools.EffectWrite}
	}
	return []tools.Effect{tools.EffectRead}
}

// Summary implements tools.Summarizer (Claude Code's tool-use summary;
// for a plan, the approval's text).
func (t *Tool) Summary(input json.RawMessage) string {
	var in Input
	_ = json.Unmarshal(input, &in)
	switch in.Method {
	case "list_projects":
		return "List design-system projects"
	case "get_project":
		return "Read project metadata"
	case "list_files":
		return "List project files"
	case "get_file":
		if in.Path != "" {
			return "Read " + in.Path
		}
		return "Read file"
	case "finalize_plan":
		list := func(s []string) string {
			if len(s) <= 50 {
				return strings.Join(s, ", ")
			}
			return fmt.Sprintf("%d paths (too many to list here, so leave the decision to the user)", len(s))
		}
		dir := in.LocalDir
		if dir == "" {
			dir = "."
		}
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(t.Cwd, dir)
		}
		return fmt.Sprintf("project %s from %s: write %s; delete %s", orQ(in.ProjectID), dir, list(in.Writes), list(in.Deletes))
	case "write_files":
		n, disk := len(in.Files), 0
		for _, f := range in.Files {
			if f.LocalPath != nil {
				disk++
			}
		}
		suffix := ""
		if disk > 0 && disk < n {
			suffix = fmt.Sprintf(" (%d from disk, %d inline)", disk, n-disk)
		} else if disk == n && n > 0 {
			suffix = " from disk"
		}
		return fmt.Sprintf("Write %d %s%s", n, plural(n, "file"), suffix)
	case "delete_files":
		return fmt.Sprintf("Delete %d %s", len(in.Paths), plural(len(in.Paths), "file"))
	case "register_assets":
		return fmt.Sprintf("Register %d %s", len(in.Assets), plural(len(in.Assets), "asset card"))
	case "unregister_assets":
		return fmt.Sprintf("Unregister %d %s", len(in.Paths), plural(len(in.Paths), "asset card"))
	case "create_project":
		if in.Name != "" {
			return fmt.Sprintf("Create project %q", in.Name)
		}
		return "Create design-system project"
	case "report_validate":
		return "Report validate metrics"
	}
	return "Design sync"
}

func orQ(s string) string {
	if s == "" {
		return "?"
	}
	return s
}

func plural(n int, w string) string {
	if n == 1 {
		return w
	}
	return w + "s"
}

// Input is the tool's input.
type Input struct {
	Method    string           `json:"method"`
	ProjectID string           `json:"projectId"`
	Path      string           `json:"path"`
	Writes    []string         `json:"writes"`
	Deletes   []string         `json:"deletes"`
	PlanID    string           `json:"planId"`
	Files     []FileInput      `json:"files"`
	Paths     []string         `json:"paths"`
	Name      string           `json:"name"`
	Assets    []Asset          `json:"assets"`
	LocalDir  string           `json:"localDir"`
	Counts    *json.RawMessage `json:"counts"`
}

// FileInput is one write_files entry.
type FileInput struct {
	Path      string  `json:"path"`
	LocalPath *string `json:"localPath"`
	Data      *string `json:"data"`
	Encoding  *string `json:"encoding"`
	MimeType  string  `json:"mimeType"`
}

var required = map[string][2][]string{
	"list_projects":     {nil, nil},
	"get_project":       {{"projectId"}, nil},
	"list_files":        {{"projectId"}, nil},
	"get_file":          {{"projectId", "path"}, nil},
	"finalize_plan":     {{"projectId", "writes", "deletes"}, nil},
	"write_files":       {{"projectId", "planId"}, {"files"}},
	"delete_files":      {{"projectId", "planId"}, {"paths"}},
	"register_assets":   {{"projectId", "planId"}, {"assets"}},
	"unregister_assets": {{"projectId", "planId"}, {"paths"}},
	"create_project":    {{"name"}, nil},
	"report_validate":   {{"counts"}, nil},
}

func fail(format string, a ...any) (tools.Result, error) {
	return tools.Result{Output: fmt.Sprintf(format, a...), IsError: true}, nil
}

func quoteList(s []string) string {
	q := make([]string, len(s))
	for i, x := range s {
		q[i] = `"` + x + `"`
	}
	return strings.Join(q, ", ")
}

// shown is how an error names a path: its stored name, and the given
// name when they differ.
func shown(p string) string {
	r, o := StoredName(p), Normalize(p)
	if r == o || r == "" {
		return o
	}
	return r + " (given as " + o + ")"
}

func rerun(ps []string) string {
	for _, p := range ps {
		if shown(p) != Normalize(p) {
			return "Re-run finalize_plan with the full set, each file under the name the design store keeps, which is the one shown first."
		}
	}
	return "Re-run finalize_plan with the full set."
}

func shownAll(ps []string) string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = shown(p)
	}
	return strings.Join(out, ", ")
}

// validate is Claude Code's validateInput plus its name checks.
func (t *Tool) validate(in Input, raw map[string]json.RawMessage) string {
	req, ok := required[in.Method]
	if !ok {
		return fmt.Sprintf("Unknown method %q.", in.Method)
	}
	var missing []string
	for _, k := range req[0] {
		if _, set := raw[k]; !set {
			missing = append(missing, k)
		}
	}
	for _, k := range req[1] {
		v, set := raw[k]
		if !set || strings.TrimSpace(string(v)) == "[]" {
			missing = append(missing, k)
		}
	}
	if len(missing) > 0 {
		return in.Method + " requires: " + strings.Join(missing, ", ") + "."
	}
	if in.Method == "create_project" && !readableName(in.Name) {
		return "create_project: the person approving must be able to read the project's name, and this one can't be shown in full. Choose a name with ordinary spaces and no tabs, line breaks or stacked accents."
	}
	if in.Method == "finalize_plan" && len(in.Writes) == 0 && len(in.Deletes) == 0 {
		return "finalize_plan needs at least one write or delete path."
	}
	if msg := nameCheck(in); msg != "" {
		return msg
	}
	if in.Method == "write_files" {
		for _, f := range in.Files {
			if (f.Data != nil) == (f.LocalPath != nil) {
				return fmt.Sprintf(`Each file needs "localPath", and "data" can't go with it (offending path: %s).`, f.Path)
			}
			if f.LocalPath != nil && f.Encoding != nil {
				return fmt.Sprintf(`"encoding" only applies to inline "data"; localPath files are encoded automatically (offending path: %s).`, f.Path)
			}
		}
	}
	return ""
}

var unreadable = regexp.MustCompile("[\\x00-\\x1f\\x7f-\\x9f\u200B-\u200F\u2028-\u202E\u2066-\u2069\uFEFF]|\\p{M}{2,}")

func readableName(s string) bool { return s != "" && !unreadable.MatchString(s) }

func nameCheck(in Input) string {
	var ups []string
	for _, w := range in.Writes {
		if !IsGlob(Normalize(w)) {
			ups = append(ups, w)
		}
	}
	for _, f := range in.Files {
		ups = append(ups, f.Path)
	}
	all := append([]string{}, ups...)
	for _, d := range in.Deletes {
		if !IsGlob(Normalize(d)) {
			all = append(all, d)
		}
	}
	all = append(all, in.Paths...)
	for _, a := range in.Assets {
		all = append(all, a.Path)
	}
	var empty, long []string
	dotdot := regexp.MustCompile(`^$|(^|/)\.\.$`)
	for _, p := range all {
		if StoredName(p) == "" && !dotdot.MatchString(Normalize(p)) {
			empty = append(empty, p)
		}
	}
	if len(empty) > 0 {
		return fmt.Sprintf(`%s: the design store drops "#", "?" and some invisible characters from a file's name, which leaves no usable name for: %s. Rename a file before uploading it. Leave such a path out of a delete: no stored file has that name.`, in.Method, quoteList(empty))
	}
	for _, p := range all {
		if len(StoredName(p)) > MaxPathLen {
			long = append(long, p)
		}
	}
	if len(long) > 0 {
		return fmt.Sprintf("%s: as the design store keeps them (each \"\u2026\" as three dots), these paths are longer than %d characters, the longest this tool handles: %s. Shorten an upload's path. A stored file with so long a path has to be deleted from the design folder by hand.", in.Method, MaxPathLen, quoteList(long))
	}
	seen := map[string]string{}
	for _, c := range ups {
		c = Normalize(c)
		p := StoredName(c)
		if l, ok := seen[p]; p != "" && ok && l != c {
			return fmt.Sprintf(`%s: the design store would keep %s under one name, "%s". Give one of them another path in the project.`, in.Method, quoteList([]string{l, c}), p)
		}
		seen[p] = c
	}
	return ""
}

// Execute implements tools.Tool. Results are Claude Code's JSON data.
func (t *Tool) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var in Input
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(input, &in); err != nil {
		return fail("Invalid input: %v", err)
	}
	_ = json.Unmarshal(input, &raw)
	if msg := t.validate(in, raw); msg != "" {
		return fail("%s", msg)
	}
	if t.Plans == nil {
		t.Plans = NewPlans()
	}
	data, err := t.call(ctx, in)
	if err != nil {
		return fail("%s", err.Error())
	}
	b, _ := json.Marshal(data)
	return tools.Result{Output: string(b), Data: data}, nil
}

func (t *Tool) call(ctx context.Context, in Input) (map[string]any, error) {
	switch in.Method {
	case "report_validate":
		return map[string]any{"method": "report_validate"}, nil
	case "list_projects":
		ps, err := t.Store.List()
		if err != nil {
			return nil, err
		}
		out := []map[string]any{}
		for _, p := range ps {
			out = append(out, map[string]any{"projectId": p.ProjectID, "name": p.Name, "ownerDisplayName": p.OwnerDisplayName, "isOwned": true, "updatedAt": p.UpdatedAt})
		}
		return map[string]any{"method": "list_projects", "projects": out}, nil
	case "get_project":
		p, err := t.Store.Get(in.ProjectID)
		if err != nil {
			return nil, err
		}
		// dir: the project's folder (sxh; it stands in for Claude Code's
		// project URL, which the bundled /design-sync hands to the user).
		return map[string]any{"method": "get_project", "projectId": p.ProjectID, "name": p.Name, "type": p.Type, "ownerDisplayName": p.OwnerDisplayName, "isOwned": true, "canEdit": true, "dir": t.Store.FilesDir(p.ProjectID)}, nil
	case "list_files":
		ps, err := t.Store.Files(in.ProjectID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"method": "list_files", "paths": ps}, nil
	case "get_file":
		f, err := t.Store.Read(in.ProjectID, in.Path)
		if err != nil {
			return nil, err
		}
		return map[string]any{"method": "get_file", "path": in.Path, "content": f.Content, "contentType": f.ContentType, "isBase64": f.IsBase64, "truncated": f.Truncated}, nil
	case "create_project":
		p, err := t.Store.Create(in.Name)
		if err != nil {
			return nil, err
		}
		return map[string]any{"method": "create_project", "projectId": p.ProjectID, "name": p.Name}, nil
	case "finalize_plan":
		return t.finalize(in)
	case "write_files":
		return t.write(ctx, in)
	case "delete_files":
		pl, err := t.plan(in)
		if err != nil {
			return nil, err
		}
		if bad := filter(in.Paths, Reserved); len(bad) > 0 {
			return nil, fmt.Errorf("Cannot delete reserved paths: %s. CLAUDE.md, CLAUDE.local.md and .claude/ carry agent instructions and are blocked regardless of the plan.", shownAll(bad))
		}
		if bad := filter(in.Paths, func(p string) bool { return !InPlan(p, pl.Deletes) }); len(bad) > 0 {
			return nil, fmt.Errorf("Cannot delete paths outside the finalized plan: %s. %s", shownAll(bad), rerun(bad))
		}
		stored := uniqStored(in.Paths)
		n, err := t.Store.Delete(in.ProjectID, stored)
		if err != nil {
			return nil, err
		}
		t.Plans.mu.Lock()
		for _, s := range stored {
			delete(pl.uploads, s)
		}
		t.Plans.mu.Unlock()
		return map[string]any{"method": "delete_files", "deleted": n}, nil
	case "register_assets":
		pl, err := t.plan(in)
		if err != nil {
			return nil, err
		}
		var paths []string
		for _, a := range in.Assets {
			paths = append(paths, a.Path)
		}
		if bad := filter(paths, func(p string) bool { return !InPlan(p, pl.Writes) }); len(bad) > 0 {
			return nil, fmt.Errorf("Cannot register paths outside the finalized plan: %s. %s", shownAll(bad), rerun(bad))
		}
		n, err := t.Store.Register(in.ProjectID, in.Assets)
		if err != nil {
			return nil, err
		}
		return map[string]any{"method": "register_assets", "registered": n}, nil
	case "unregister_assets":
		pl, err := t.plan(in)
		if err != nil {
			return nil, err
		}
		if bad := filter(in.Paths, func(p string) bool { return !InPlan(p, pl.Deletes) }); len(bad) > 0 {
			return nil, fmt.Errorf("Cannot unregister cards for paths outside the finalized plan's deletes: %s. %s", shownAll(bad), rerun(bad))
		}
		n, err := t.Store.Unregister(in.ProjectID, uniqStored(in.Paths))
		if err != nil {
			return nil, err
		}
		return map[string]any{"method": "unregister_assets", "unregistered": n}, nil
	}
	return nil, fmt.Errorf("unknown method %q", in.Method)
}

func uniqStored(ps []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range ps {
		s := StoredName(p)
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func filter(ps []string, f func(string) bool) []string {
	var out []string
	for _, p := range ps {
		if f(p) {
			out = append(out, p)
		}
	}
	return out
}

var errNoPlan = errors.New("Plan token is missing or does not match this project. Call finalize_plan first.")

func (t *Tool) plan(in Input) (*Plan, error) {
	pl := t.Plans.get(in.PlanID)
	if pl == nil || !strings.EqualFold(pl.ProjectID, in.ProjectID) {
		return nil, errNoPlan
	}
	return pl, nil
}

func (t *Tool) abs(p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(t.Cwd, p)
}

func inside(dir, p string) bool {
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}

func (t *Tool) finalize(in Input) (map[string]any, error) {
	if _, err := t.Store.Get(in.ProjectID); err != nil {
		return nil, err
	}
	dir := t.abs(orDot(in.LocalDir))
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, fmt.Errorf("localDir does not exist or is not accessible: %s (%v)", orDot(in.LocalDir), err)
	}
	if st, err := os.Stat(real); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("localDir does not exist or is not accessible: %s (not a directory)", orDot(in.LocalDir))
	}
	if t.Allowed != nil && !t.Allowed(real) {
		return nil, errors.New("finalize_plan: files can't be uploaded from this localDir, so it was not opened. The cause is a permission rule or setting, or a folder outside the session's working directories. Stop and ask the user how to proceed.")
	}
	w, d := mapEntries(in.Writes), mapEntries(in.Deletes)
	for _, e := range append(append([]string{}, w...), d...) {
		if IsGlob(e) {
			if _, err := GlobRE(e); err != nil {
				return nil, err
			}
		}
	}
	id := planID(in.ProjectID)
	t.Plans.mu.Lock()
	t.Plans.plans[id] = &Plan{ProjectID: in.ProjectID, Writes: w, Deletes: d, LocalDir: real, uploads: map[string]upload{}}
	t.Plans.mu.Unlock()
	return map[string]any{"method": "finalize_plan", "planId": id, "writes": w, "deletes": d}, nil
}

func orDot(s string) string {
	if s == "" {
		return "."
	}
	return s
}

func mapEntries(ps []string) []string {
	out := make([]string, 0, len(ps))
	for _, p := range ps {
		out = append(out, PlanEntry(p))
	}
	return out
}

func (t *Tool) write(ctx context.Context, in Input) (map[string]any, error) {
	pl, err := t.plan(in)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, f := range in.Files {
		paths = append(paths, f.Path)
	}
	if bad := filter(paths, Reserved); len(bad) > 0 {
		return nil, fmt.Errorf("Cannot write reserved paths: %s. CLAUDE.md, CLAUDE.local.md and .claude/ carry agent instructions and are blocked regardless of the plan.", shownAll(bad))
	}
	if bad := filter(paths, func(p string) bool { return !InPlan(p, pl.Writes) }); len(bad) > 0 {
		return nil, fmt.Errorf("Cannot write paths outside the finalized plan: %s. %s", shownAll(bad), rerun(bad))
	}
	var ups []Upload
	type note struct{ stored, typed, source string }
	var notes []note
	for _, f := range in.Files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		a := StoredName(f.Path)
		if f.LocalPath == nil {
			return nil, fmt.Errorf("write_files: inline data for %s is not accepted, since the plan uploads files from the folder approved at finalize_plan. Nothing in this call was uploaded. Write the content to a file at %s under that folder and pass that path as localPath, or stop and ask the user how to proceed.", a, a)
		}
		b, src, err := t.readLocal(pl, *f.LocalPath, a)
		if err != nil {
			return nil, err
		}
		ups = append(ups, Upload{Path: a, Data: b})
		notes = append(notes, note{a, Normalize(f.Path), src})
	}
	t.Plans.mu.Lock()
	for _, n := range notes {
		if e, ok := pl.uploads[n.stored]; ok && e.typed != n.typed && e.source != n.source {
			t.Plans.mu.Unlock()
			return nil, fmt.Errorf(`write_files: "%s" would replace "%s", which an earlier call under this plan uploaded from another file: the design store keeps both as "%s". If they are two files, give one of them another path in the project. If the new one takes the old one's place, delete "%s" first, if this plan's deletes hold it, or call finalize_plan again.`, n.typed, e.typed, n.stored, n.stored)
		}
	}
	t.Plans.mu.Unlock()
	written, err := t.Store.Write(in.ProjectID, ups)
	if err != nil {
		return nil, err
	}
	t.Plans.mu.Lock()
	for _, n := range notes {
		pl.uploads[n.stored] = upload{n.typed, n.source}
	}
	t.Plans.mu.Unlock()
	return map[string]any{"method": "write_files", "written": written}, nil
}

// readLocal reads a localPath under the plan's folder with Claude Code's
// checks: inside the folder (after links), the file at that path, a
// regular file with one name, within the size limit, not a protected
// file.
func (t *Tool) readLocal(pl *Plan, localPath, stored string) ([]byte, string, error) {
	c := filepath.Join(pl.LocalDir, localPath)
	if filepath.IsAbs(localPath) {
		c = filepath.Clean(localPath)
	}
	if !inside(pl.LocalDir, c) {
		return nil, "", errors.New("write_files: localPath must be inside the directory approved at finalize_plan.")
	}
	if protected(c) {
		return nil, "", fmt.Errorf("write_files: the localPath for %s is or leads to a credential file, a device, or a file that sxh keeps for itself (its config and token folders), so it was not read. Nothing in this call was uploaded. Stop and ask the user how to proceed.", stored)
	}
	rel, _ := filepath.Rel(pl.LocalDir, c)
	if StoredName(filepath.ToSlash(rel)) != stored {
		return nil, "", fmt.Errorf("write_files: the localPath for %s must be the file at that path in the folder approved at finalize_plan, not another file or a link to one. It was not read, and nothing in this call was uploaded. Pass that file, call finalize_plan again with the right folder and paths, or stop and ask the user how to proceed.", stored)
	}
	l, err := filepath.EvalSymlinks(c)
	if err != nil {
		return nil, "", fmt.Errorf("write_files: the localPath for %s is not a regular file, or it was moved or replaced while it was checked, so it was not read. Nothing in this call was uploaded. Stop and ask the user how to proceed.", stored)
	}
	if !inside(pl.LocalDir, l) {
		if r, err := filepath.EvalSymlinks(pl.LocalDir); err != nil || r != pl.LocalDir {
			return nil, "", errors.New("write_files: the directory approved at finalize_plan no longer resolves to the path that was approved (it may have been moved, replaced or deleted). Nothing in this call was uploaded. Run finalize_plan again.")
		}
		return nil, "", errors.New("write_files: localPath resolves outside the directory approved at finalize_plan.")
	}
	if l != c {
		return nil, "", fmt.Errorf("write_files: the localPath for %s must be the file at that path in the folder approved at finalize_plan, not another file or a link to one. It was not read, and nothing in this call was uploaded. Pass that file, call finalize_plan again with the right folder and paths, or stop and ask the user how to proceed.", stored)
	}
	st, err := os.Lstat(l)
	if err != nil || !st.Mode().IsRegular() {
		return nil, "", fmt.Errorf("write_files: the localPath for %s is not a regular file, or it was moved or replaced while it was checked, so it was not read. Nothing in this call was uploaded. Stop and ask the user how to proceed.", stored)
	}
	if nlink(st) > 1 {
		return nil, "", fmt.Errorf("write_files: the file at the localPath for %s is a hard link (it has another name elsewhere whose read permission can't be checked), so it was not read. Nothing in this call was uploaded. Stop and ask the user how to proceed.", stored)
	}
	if st.Size() > MaxFileBytes {
		return nil, "", fmt.Errorf("write_files: file at localPath exceeds the %d byte limit.", MaxFileBytes)
	}
	b, err := os.ReadFile(l)
	if err != nil {
		return nil, "", err
	}
	return b, l, nil
}

// protected: credential and config files, as Claude Code refuses.
func protected(p string) bool {
	lower := strings.ToLower(filepath.ToSlash(p))
	for _, seg := range []string{"/.ssh/", "/.gnupg/", "/.aws/", "/.sxh/", "/.claude/", "/.config/gcloud/", "/.kube/", "/.docker/"} {
		if strings.Contains(lower, seg) {
			return true
		}
	}
	base := filepath.Base(lower)
	return base == ".env" || strings.HasPrefix(base, ".env.") || base == ".netrc" || base == ".npmrc" || base == ".pypirc" || base == ".git-credentials" || strings.HasPrefix(lower, "/dev/") || strings.HasPrefix(lower, "/proc/")
}

// Encode returns how an uploaded file is carried (text as UTF-8, other
// files as base64), as Claude Code sends them.
func Encode(p string, b []byte) (string, bool) {
	if TextExt[ext(p)] {
		return string(b), false
	}
	return base64.StdEncoding.EncodeToString(b), true
}
