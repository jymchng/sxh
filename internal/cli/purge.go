package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/sxh-io/sxh/internal/cli/cmdline"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/pkg/client"
)

// `sxh purge [path]` is Claude Code's `claude purge`: it deletes a
// project's sxh data from this computer. Besides the files under
// ~/.sxh (transcripts, tasks, todos, plans, file history, prompt
// history lines and the project's entry in ~/.sxh.json) a project's
// sessions live in sxh-daemon, so they are deleted there too
// (session.delete); without a running daemon they are listed as not
// checked.

func purgeCommand() *cmdline.Command {
	return &cmdline.Command{
		Name: "purge", StrictArgs: true, Args: []cmdline.Arg{{Name: "[path]"}},
		Summary: "Delete a project's sxh data (transcripts, tasks, file history, and its entry in ~/.sxh.json) from this computer only",
		Options: []*cmdline.Option{
			opt("--all", "Delete data for every project (can't be used with [path])"),
			opt("--dry-run", "List what would be deleted without deleting anything"),
			opt("-i, --interactive", "Ask before deleting each item"),
			opt("-y, --yes", "Skip confirmation prompt"),
		},
		Run: func(p *cmdline.Parsed) int {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			return report(os.Stderr, purge(ctx, p, os.Stdin, os.Stdout))
		},
	}
}

// purgeItem is one thing purge deletes. kind is "dir", "file",
// "session", "config" or "filter"; path what the plan names; desc the
// line under it; group the name of its kind in the list of what was
// deleted (Claude Code 2.1.346's layout, measured on the live binary:
// docs/cc-parity/captures/cc-2.1.346/purge/).
type purgeItem struct {
	kind, path, desc, group string
	del                     func() error
}

// String is the item as the plan and the -i question show it.
func (it purgeItem) String() string {
	pad := " "
	if it.kind == "dir" || it.kind == "file" {
		pad = "    "
	}
	return it.kind + ":" + pad + it.path + "\n           " + it.desc
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

// purgeDial connects to the daemon (replaced in tests).
var purgeDial = func(ctx context.Context) (*client.Client, error) { return connect(ctx) }

// transcriptsGroup names the project folders in purge's lists;
// transcriptsOnly names a folder that another project with a similar
// name shares, where only this project's sessions go (Claude Code
// 2.1.353).
const (
	transcriptsGroup = "project transcripts (.jsonl) and memory/"
	transcriptsOnly  = "project transcripts (.jsonl)"
)

// purgeFailure is one thing purge could not delete: the group it
// belongs to and why.
type purgeFailure struct{ group, why string }

// readFault words why a folder could not be read, as Claude Code does.
func readFault(err error) string {
	switch {
	case errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EPERM):
		return "permission denied, or another program has the file open (EACCES)"
	case errors.Is(err, syscall.EROFS):
		return "the disk is read-only (EROFS)"
	case errors.Is(err, syscall.EBUSY):
		return "another program is using the file (EBUSY)"
	}
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

// isLink reports whether path itself is a symbolic link.
func isLink(path string) bool {
	fi, err := os.Lstat(path)
	return err == nil && fi.Mode()&os.ModeSymlink != 0
}

// transcriptsItem is the purge item of one project folder. A folder
// that is a link is left as it is (Claude Code 2.1.345: purge "now
// exits with status 1 and lists what to delete by hand"): another
// project may use what lies behind it, and removing the link alone
// would report success while the transcripts stay.
//
// mine is nil for a folder that is the project's alone, which goes as a
// whole. In a folder shared with a similarly named project (`my-app`
// and `my_app` have one folder) it lists this project's sessions: only
// their transcripts and session folders go, and the other project's
// sessions, the memory and every other file stay (Claude Code 2.1.352
// and 2.1.353).
func transcriptsItem(dir string, all bool, mine []string) purgeItem {
	it := purgeItem{kind: "dir", path: dir, desc: transcriptsGroup, group: transcriptsGroup}
	if all {
		it.group = "all " + transcriptsGroup
	}
	if mine != nil {
		it.desc, it.group = transcriptsOnly, transcriptsOnly
	}
	it.del = func() error {
		if mine != nil && !isLink(dir) {
			var first error
			for _, id := range mine {
				for _, path := range []string{filepath.Join(dir, id+".jsonl"), filepath.Join(dir, id)} {
					if err := os.RemoveAll(path); err != nil && first == nil {
						first = err
					}
				}
			}
			return first
		}
		if isLink(dir) {
			if all {
				return plainf("%s is a link, so it was left. Delete what sxh saved behind it, then remove the link if this message stays.", dir)
			}
			return plainf("%s is a link, so it was left. Another project may use the folder behind it. Delete only what this project saved there, then remove the link if this message stays.", dir)
		}
		return os.RemoveAll(dir)
	}
	return it
}

func purge(ctx context.Context, p *cmdline.Parsed, stdin io.Reader, w io.Writer) error {
	all := p.Has("all")
	if all && len(p.Args) > 0 {
		return plain("Use either a path or --all, not both.")
	}
	if all && p.Has("interactive") {
		return plain("-i/--interactive doesn't work with --all.")
	}
	layout := sxhhome.Default()
	project := ""
	if !all {
		project = "."
		if len(p.Args) > 0 {
			project = p.Args[0]
		}
		abs, err := filepath.Abs(project)
		if err != nil {
			return err
		}
		project = filepath.Clean(abs)
	}
	var warnings []string
	var items []purgeItem
	// failures found while planning: what purge cannot even list.
	var failed []purgeFailure
	sessions := map[string]bool{}
	sessionGroup := func(what string) string {
		if all {
			return "all session " + what
		}
		return "session " + what
	}

	// The project's subfolders (its worktrees inside it included) are
	// purged with it, as Claude Code does.
	var subDirs, subCwds []string
	if !all {
		subDirs, subCwds = subfolderProjects(layout, project)
	}
	var memLines []string
	memElsewhere := false
	if !all {
		memLines, memElsewhere = memoryNotes(ctx, layout, project)
	}

	// The daemon's sessions of the project.
	if c, err := purgeDial(ctx); err == nil {
		defer c.Close()
		list, err := c.SessionList(ctx, client.SessionListOptions{WorkspacePath: project})
		if err != nil {
			warnings = append(warnings, "the sessions of sxh-daemon were not checked: "+err.Error())
		}
		for _, cwd := range subCwds {
			more, err := c.SessionList(ctx, client.SessionListOptions{WorkspacePath: cwd})
			if err == nil {
				list = append(list, more...)
			}
		}
		for _, s := range list {
			if !all && !within(project, filepath.Clean(s.WorkspacePath)) {
				continue
			}
			if sessions[s.ID] {
				continue
			}
			id := s.ID
			sessions[id] = true
			desc := "session in sxh-daemon"
			if n := s.Metadata["name"]; n != "" {
				desc += " (" + n + ")"
			}
			items = append(items, purgeItem{kind: "session", path: id, desc: desc, group: "sessions in sxh-daemon", del: func() error {
				if _, err := c.SessionAttach(ctx, id, "admin"); err != nil {
					return err
				}
				_, err := c.SessionDelete(ctx, id)
				return err
			}})
		}
	} else {
		warnings = append(warnings, "sxh-daemon is not running, so its sessions were not checked (start it with `sxh daemon start` to delete them too)")
	}

	// Project folders: transcripts, subagent transcripts, saved tool
	// output, project memory. A folder that cannot be read is not
	// purged and counts as a failure (Claude Code 2.1.346: purge "now
	// lists the folder and exits with status 1").
	unreadable := func(dir string, err error) {
		why := fmt.Sprintf("Couldn't read the transcripts in %s: %s. They stay, with their sessions' edit history, task lists and debug logs. Fix the cause and run the command again.", dir, readFault(err))
		fmt.Fprintln(purgeStderr, why)
		group := transcriptsGroup
		if all {
			group = "all " + group
		}
		failed = append(failed, purgeFailure{group, why})
	}
	var projectDirs []string
	if all {
		entries, err := os.ReadDir(layout.Projects())
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			unreadable(layout.Projects(), err)
		}
		for _, e := range entries {
			// A linked entry is listed too: it is reported, not followed.
			if e.IsDir() || e.Type()&os.ModeSymlink != 0 {
				projectDirs = append(projectDirs, filepath.Join(layout.Projects(), e.Name()))
			}
		}
	} else {
		if dir := layout.Project(project); exists(dir) {
			projectDirs = append(projectDirs, dir)
		}
		projectDirs = append(projectDirs, subDirs...)
	}
	var transcripts []purgeItem
	// similar lists what stays in the folders this project shares with
	// a similarly named one.
	var similar []sharedFolder
	for _, dir := range projectDirs {
		files, err := os.ReadDir(dir)
		if err != nil {
			unreadable(dir, err)
			continue
		}
		var mine []string
		if !all {
			var shared sharedFolder
			if mine, shared = splitSharedFolder(dir, project, files); mine != nil {
				similar = append(similar, shared)
			}
		}
		if mine == nil {
			for _, f := range files {
				if id, ok := strings.CutSuffix(f.Name(), ".jsonl"); ok {
					sessions[id] = true
				}
			}
		}
		for _, id := range mine {
			sessions[id] = true
		}
		if mine != nil && len(mine) == 0 {
			// Nothing of this project in the shared folder.
			continue
		}
		it := transcriptsItem(dir, all, mine)
		if memElsewhere && !all && dir == layout.Project(project) {
			it.desc += "; any memory kept elsewhere stays"
		}
		transcripts = append(transcripts, it)
	}
	ids := make([]string, 0, len(sessions))
	for id := range sessions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	// By kind, in Claude Code's order: tasks, debug logs, file edit
	// history, then the transcripts; sxh's own kinds before them.
	for _, k := range []struct {
		desc, group string
		path        func(id string) string
	}{
		{"tasks for session ", sessionGroup("task lists"), layout.Tasks},
		{"todos for session ", sessionGroup("todo lists"), layout.Todos},
		{"plan for session ", sessionGroup("plans"), layout.Plan},
		{"debug log for session ", sessionGroup("debug logs"), func(id string) string { return layout.Join(sxhhome.DebugDir, id+".txt") }},
		{"file edit history for session ", sessionGroup("file edit history"), layout.FileHistory},
		{"hook environment for session ", sessionGroup("hook environments"), layout.SessionEnv},
	} {
		for _, id := range ids {
			if path := k.path(id); exists(path) {
				items = append(items, fileItem(k.desc+id, k.group, path))
			}
		}
	}
	items = append(items, transcripts...)

	// The ~/.sxh.json entry and the prompt history lines.
	global := layout.GlobalFile()
	for _, key := range globalProjects(global, project) {
		key := key
		desc := "project entry in " + tildePath(global) + " (trust, history, MCP servers)"
		items = append(items, purgeItem{kind: "config", path: fmt.Sprintf("projects[%q]", key), desc: desc, group: desc,
			del: func() error { return dropGlobalProject(global, key) }})
	}
	if n := historyCount(layout.History(), project); n > 0 {
		hist := layout.History()
		desc := fmt.Sprintf("%d prompt(s) typed in %s", n, projectWord(project))
		items = append(items, purgeItem{kind: "filter", path: hist, desc: desc, group: desc,
			del: func() error { return filterHistory(hist, project) }})
	}

	what := project
	if all {
		what = "all projects"
	}
	// failure reports what could not be deleted and sets the exit status.
	failure := func(failed []purgeFailure) error {
		var b strings.Builder
		fmt.Fprintf(&b, "Couldn't delete %d %s:", len(failed), plural(len(failed), "item"))
		last := ""
		for _, f := range failed {
			if f.group != last {
				b.WriteString("\n  " + f.group)
				last = f.group
			}
			b.WriteString("\n    " + f.why)
		}
		return plain(b.String())
	}
	if len(items) == 0 {
		for _, m := range warnings {
			fmt.Fprintln(purgeStderr, "Warning: "+m)
		}
		if len(failed) > 0 && !p.Has("dry-run") {
			return failure(failed)
		}
		if len(failed) > 0 {
			return nil
		}
		// Claude Code 2.1.346 says so on standard error and exits 1.
		if all {
			return plainf("No sxh project data found under %s.", layout.Root)
		}
		return plainf("No sxh project data found for %s under %s.", project, layout.Root)
	}
	fmt.Fprintf(w, "\nPurge plan for %s:\n\n", what)
	for _, it := range items {
		fmt.Fprintln(w, "  "+it.String())
	}
	fmt.Fprintln(w)
	if len(warnings) > 0 {
		for _, m := range warnings {
			fmt.Fprintln(w, "Warning: "+m)
		}
	}
	for _, l := range memLines {
		fmt.Fprintln(w, l)
	}
	fmt.Fprintln(w, "\nPurging deletes data only on this computer.")
	if !all {
		for _, l := range worktreeLines(ctx, layout, project) {
			fmt.Fprintln(w, l)
		}
		for _, l := range similarLines(similar) {
			fmt.Fprintln(w, l)
		}
	}
	if p.Has("dry-run") {
		fmt.Fprintf(w, "Dry run: %d item(s) would be deleted.\n", len(items))
		return nil
	}
	in := bufio.NewReader(stdin)
	ask := func(q string) string {
		fmt.Fprint(w, q+" ")
		line, _ := in.ReadString('\n')
		return strings.ToLower(strings.TrimSpace(line))
	}
	todo := items
	if p.Has("interactive") {
		todo = nil
		for i, it := range items {
			a := ask(fmt.Sprintf("[%d/%d] %s\nDelete? [y/N/a = this and all remaining]", i+1, len(items), it))
			if a == "a" {
				todo = append(todo, items[i:]...)
				break
			}
			if a == "y" || a == "yes" {
				todo = append(todo, it)
			}
		}
		if len(todo) == 0 {
			fmt.Fprintln(w, "Stopped. Nothing was deleted.")
			return nil
		}
	} else if !p.Has("yes") {
		q := fmt.Sprintf("Delete %d %s for %s from this computer? This can't be undone. [y/N]", len(items), plural(len(items), "item"), what)
		if all {
			q = fmt.Sprintf("Delete %d %s for all projects from this computer? This can't be undone. [y/N]", len(items), plural(len(items), "item"))
		}
		if a := ask(q); a != "y" && a != "yes" {
			fmt.Fprintln(w, "Stopped. Nothing was deleted.")
			return nil
		}
	}
	var deleted []string
	seen := map[string]bool{}
	for _, it := range todo {
		if err := it.del(); err != nil {
			why := err.Error()
			var pl plain
			if !errors.As(err, &pl) {
				why = fmt.Sprintf("Could not delete %s \u2014 %v", it.path, err)
			}
			failed = append(failed, purgeFailure{it.group, why})
			continue
		}
		if !seen[it.group] {
			seen[it.group] = true
			deleted = append(deleted, it.group)
		}
	}
	if len(deleted) > 0 {
		fmt.Fprintln(w, "Deleted:")
		for _, g := range deleted {
			fmt.Fprintln(w, "  "+g)
		}
	}
	if len(failed) > 0 {
		// What is left stays findable: a linked or unreadable folder
		// still holds its transcripts, so the next purge lists it again.
		return failure(failed)
	}
	if all {
		fmt.Fprintf(w, "Purged %d %s across all projects.\n", len(todo), plural(len(todo), "item"))
	} else if len(todo) < len(items) {
		fmt.Fprintf(w, "Purged %d of %d %s for %s.\n", len(todo), len(items), plural(len(items), "item"), project)
	} else {
		fmt.Fprintf(w, "Purged %d %s for %s.\n", len(todo), plural(len(todo), "item"), project)
	}
	return nil
}

// purgeStderr is where purge's notes go (replaced in tests).
var purgeStderr io.Writer = os.Stderr

// tildePath shows a path below the home directory with "~".
func tildePath(path string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if rel, err := filepath.Rel(home, path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "~/" + filepath.ToSlash(rel)
		}
	}
	return path
}

func projectWord(project string) string {
	if project == "" {
		return "every project"
	}
	return "this project"
}

func exists(path string) bool { _, err := os.Lstat(path); return err == nil }

// fileItem is a session's file or folder below ~/.sxh. os.RemoveAll
// removes a link without following it.
func fileItem(desc, group, path string) purgeItem {
	kind := "file"
	if fi, err := os.Lstat(path); err == nil && fi.IsDir() {
		kind = "dir"
	}
	return purgeItem{kind: kind, path: path, desc: desc, group: group, del: func() error { return os.RemoveAll(path) }}
}

// historyMatches reports a history line of the project ("" = any).
func historyMatches(line []byte, project string) bool {
	if project == "" {
		return true
	}
	var r sxhhome.HistoryRecord
	return json.Unmarshal(line, &r) == nil && filepath.Clean(r.Project) == project
}

func historyCount(path, project string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	n := 0
	for _, line := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(line)) > 0 && historyMatches(line, project) {
			n++
		}
	}
	return n
}

// filterHistory rewrites history.jsonl without the project's lines.
func filterHistory(path, project string) error {
	if fi, err := os.Lstat(path); err == nil && !fi.Mode().IsRegular() {
		return fmt.Errorf("history.jsonl was not removed \u2014 it is a symlink. Remove the prompts from the file that it points to")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var keep bytes.Buffer
	for _, line := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 || historyMatches(line, project) {
			continue
		}
		keep.Write(line)
		keep.WriteByte('\n')
	}
	return sxhhome.WriteFileAtomic(path, keep.Bytes(), 0o600)
}

// globalProjects lists the keys of ~/.sxh.json "projects" that purge
// removes: the project's, or all of them ("" project).
func globalProjects(path, project string) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc struct {
		Projects map[string]json.RawMessage `json:"projects"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return nil
	}
	var keys []string
	for k := range doc.Projects {
		if project == "" || filepath.Clean(k) == project {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

// dropGlobalProject removes one entry of ~/.sxh.json "projects",
// keeping every other key as it is.
func dropGlobalProject(path, key string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("couldn't remove projects[%q] from .sxh.json: %v", key, err)
	}
	var projects map[string]json.RawMessage
	if err := json.Unmarshal(doc["projects"], &projects); err != nil {
		return err
	}
	delete(projects, key)
	b, _ := json.Marshal(projects)
	doc["projects"] = b
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return sxhhome.WriteFileAtomic(path, append(out, '\n'), 0o600)
}
