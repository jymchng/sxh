package cli

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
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
var purgeDial = func(ctx context.Context) (*client.Client, error) { return connectStarting(ctx) }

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
	// Claude Code 2.1.358 names memory/ only for a folder that has one.
	it := purgeItem{kind: "dir", path: dir, desc: transcriptsOnly, group: transcriptsOnly}
	if fi, err := os.Stat(filepath.Join(dir, "memory")); err == nil && fi.IsDir() && mine == nil {
		it.desc, it.group = transcriptsGroup, transcriptsGroup
	}
	if all {
		it.group = "all " + it.group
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
	// tty is the terminal the questions with a list are asked on: which
	// project, when no path is given, and each item with -i.
	var tty *askTerminal
	defer func() {
		if tty != nil {
			tty.close()
		}
	}()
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
		if len(p.Args) == 0 {
			// Claude Code 2.1.358: without a path it asks which project,
			// and says so where it cannot ask.
			t, err := openAskTerminal()
			switch {
			case errors.Is(err, errNoScreen):
				return plain(noScreenText)
			case err != nil:
				return plain(noKeyboardText + "\nOr name a project path, without -i: sxh purge <path>. Add --dry-run to see what it would delete.")
			}
			tty = t
			picked, ok := pickProject(tty, project, globalProjectsInOrder(layout.GlobalFile()))
			if !ok {
				return plain("Stopped. Nothing was deleted.")
			}
			project = picked
		}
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
		if memElsewhere && !all && dir == layout.Project(project) && it.desc == transcriptsGroup {
			it.desc += "; any memory kept elsewhere stays"
		}
		transcripts = append(transcripts, it)
	}
	// What an earlier purge of this project left behind, by its record
	// (Claude Code 2.1.358, state/deleted-transcripts): the sessions
	// whose transcripts are gone still have their folders listed.
	recordDir := layout.Join("state", "deleted-transcripts")
	if !all {
		for _, id := range purgeRecordSessions(recordDir, project) {
			sessions[id] = true
		}
	}
	ids := make([]string, 0, len(sessions))
	for id := range sessions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	// --all takes Claude Code's folders whole (2.1.358): projects,
	// tasks, debug, file-history and the prompt history, so that what
	// no transcript names any more goes too. A linked project folder
	// keeps the entry-by-entry plan, which reports the link.
	whole := map[string]bool{}
	var wholeItems []purgeItem
	if all {
		linked := isLink(layout.Projects())
		for _, dir := range projectDirs {
			linked = linked || isLink(dir)
		}
		if !linked && len(failed) == 0 && len(projectDirs) > 0 {
			desc := "all project transcripts (.jsonl) and files saved from connectors"
			for _, dir := range projectDirs {
				if fi, err := os.Stat(filepath.Join(dir, "memory")); err == nil && fi.IsDir() {
					desc = "all project transcripts (.jsonl), memory/ and files saved from connectors"
					break
				}
			}
			transcripts = []purgeItem{fileItem(desc, desc, layout.Projects())}
		}
		for _, k := range []struct{ desc, path string }{
			{"all session task lists", layout.Join(sxhhome.TasksDir)},
			{"all session debug logs", layout.Join(sxhhome.DebugDir)},
			{"all session file edit history", layout.Join(sxhhome.FileHistoryDir)},
		} {
			// Not when a project folder could not be read: its sessions'
			// task lists, debug logs and edit history stay, as the
			// message says, and nothing tells which ones they are.
			if fi, err := os.Lstat(k.path); err == nil && fi.IsDir() && len(failed) == 0 {
				whole[k.desc] = true
				wholeItems = append(wholeItems, fileItem(k.desc, k.desc, k.path))
			}
		}
	}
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
		if whole[k.group] {
			continue // the folder goes whole
		}
		for _, id := range ids {
			if path := k.path(id); exists(path) {
				items = append(items, fileItem(k.desc+id, k.group, path))
			}
		}
	}
	if all {
		// Claude Code's order: the project folders first.
		items = append(items, transcripts...)
		items = append(items, wholeItems...)
		if hist := layout.History(); exists(hist) && !isLink(hist) {
			desc := "prompt history across all projects"
			items = append(items, fileItem(desc, desc, hist))
		}
	} else {
		items = append(items, transcripts...)
	}

	// The ~/.sxh.json entry and the prompt history lines.
	global := layout.GlobalFile()
	for _, key := range globalProjects(global, project) {
		key := key
		desc := "project entry in " + tildePath(global) + " (trust, history, MCP servers)"
		items = append(items, purgeItem{kind: "config", path: fmt.Sprintf("projects[%q]", key), desc: desc, group: desc,
			del: func() error { return dropGlobalProject(global, key) }})
	}
	if n := historyCount(layout.History(), project); n > 0 && !(all && exists(layout.History()) && !isLink(layout.History())) {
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
	// What purge leaves on purpose (Claude Code 2.1.358, on stderr).
	if all && exists(layout.Join(sxhhome.ShellSnapshotsDir)) {
		fmt.Fprintln(purgeStderr, "shell-snapshots/ are not project-scoped and will not be touched")
	}
	if backups := layout.Backups(); exists(backups) {
		entry := "this project entry"
		if all {
			entry = "project entries"
		}
		// sxhhome keeps five, as Claude Code does.
		fmt.Fprintf(purgeStderr, "backups/ may still contain %s in old %s snapshots (%s); at most 5 are kept and they rotate out automatically\n",
			entry, filepath.Base(global), backups)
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
	// counted lists the groups of items in their order, each once, with
	// the number of its items when more than one (Claude Code:
	// "session task lists (2)").
	counted := func(list []purgeItem) []string {
		var names []string
		n := map[string]int{}
		for _, it := range list {
			if n[it.group] == 0 {
				names = append(names, it.group)
			}
			n[it.group]++
		}
		for i, g := range names {
			if n[g] > 1 {
				names[i] = fmt.Sprintf("%s (%d)", g, n[g])
			}
		}
		return names
	}
	var done, skipped []purgeItem
	del := func(it purgeItem) {
		if err := it.del(); err != nil {
			why := err.Error()
			var pl plain
			if !errors.As(err, &pl) {
				why = fmt.Sprintf("Could not delete %s \u2014 %v", it.path, err)
			}
			failed = append(failed, purgeFailure{it.group, why})
			return
		}
		done = append(done, it)
	}
	stopped := false
	if p.Has("interactive") {
		// Claude Code 2.1.358 asks about each item with a list (Delete,
		// Skip, Delete this and all remaining, Stop) that reads the
		// keyboard, never stdin.
		if tty == nil {
			t, err := openAskTerminal()
			switch {
			case errors.Is(err, errNoScreen):
				return plain(noScreenText + "\nStopped. Nothing was deleted.")
			case err != nil:
				return plain(noKeyboardText + "\nOr run without -i to confirm the whole list once; that [y/N] prompt reads stdin.\nStopped. Nothing was deleted.")
			}
			tty = t
		}
		rows := []selectRow{{label: "Delete"}, {label: "Skip"}, {label: "Delete this and all remaining"}, {label: "Stop"}}
		bold := func(s string) string {
			if !tty.color {
				return s
			}
			return "\x1b[1m" + s + "\x1b[0m"
		}
	each:
		for i, it := range items {
			head := fmt.Sprintf("[%d/%d] %s", i+1, len(items), it)
			for _, l := range strings.Split(head, "\n") {
				fmt.Fprintln(tty.screen, bold(l))
			}
			choice, ok := tty.ask(rows, 0)
			if !ok {
				choice = 3
			}
			switch choice {
			case 0:
				del(it)
			case 1:
				skipped = append(skipped, it)
			case 2:
				for _, rest := range items[i:] {
					del(rest)
				}
				break each
			default:
				skipped = append(skipped, items[i:]...)
				stopped = true
				break each
			}
		}
	} else {
		if !p.Has("yes") {
			// Claude Code: "item(s)" for a project, "items" for all.
			q := fmt.Sprintf("Delete %d item(s) for %s from this computer? This can't be undone. [y/N]", len(items), what)
			if all {
				q = fmt.Sprintf("Delete %d %s for all projects from this computer? This can't be undone. [y/N]", len(items), plural(len(items), "item"))
			}
			if a := ask(q); a != "y" && a != "yes" {
				// On stderr, with status 1 (Claude Code 2.1.358).
				return plain("Stopped. Nothing was deleted.")
			}
		}
		for _, it := range items {
			del(it)
		}
	}
	if len(done) > 0 {
		fmt.Fprintln(w, "Deleted:")
		for _, g := range counted(done) {
			fmt.Fprintln(w, "  "+g)
		}
	}
	if len(skipped) > 0 {
		fmt.Fprintln(w, "Not deleted, because you skipped or stopped:")
		for _, g := range counted(skipped) {
			fmt.Fprintln(w, "  "+g)
		}
	}
	if !all {
		// A purge that deleted some items and left others writes down
		// the sessions and folders, so that the next one finds what no
		// transcript names any more; a complete one removes the record.
		if left := len(skipped) + len(failed); left > 0 && len(done) > 0 {
			folders := make([]string, 0, len(projectDirs))
			for _, d := range projectDirs {
				folders = append(folders, filepath.Base(d))
			}
			if err := writePurgeRecord(recordDir, purgeRecord{ProjectPaths: []string{project}, SessionIDs: ids, ProjectFolders: folders}); err == nil {
				fmt.Fprintf(w, "Saved the session ids and folder names of what's left, with this project's path, in %s so that the next purge can find them.\n", recordDir)
			}
		} else if left == 0 {
			dropPurgeRecords(recordDir, project)
		}
	}
	if len(failed) > 0 {
		// What is left stays findable: a linked or unreadable folder
		// still holds its transcripts, so the next purge lists it again.
		return failure(failed)
	}
	switch {
	case stopped:
		return plainf("Stopped. %d %s deleted.", len(done), plural(len(done), "item"))
	case all:
		fmt.Fprintf(w, "Purged %d %s across all projects.\n", len(done), plural(len(done), "item"))
	case p.Has("interactive"):
		fmt.Fprintf(w, "Purged %d of %d %s for %s.\n", len(done), len(items), plural(len(items), "item"), project)
	default:
		fmt.Fprintf(w, "Purged %d %s for %s.\n", len(done), plural(len(done), "item"), project)
	}
	return nil
}

// purgeRecord is what a purge that stopped half way leaves in
// state/deleted-transcripts, with Claude Code's keys (2.1.358, live:
// one JSON file, mode 0600, in folders of mode 0700).
type purgeRecord struct {
	ProjectPaths   []string `json:"projectPaths"`
	SessionIDs     []string `json:"sessionIds"`
	ProjectFolders []string `json:"projectFolders"`
}

// purgeRecords reads the records of dir that name project, with their
// files.
func purgeRecords(dir, project string) (recs []purgeRecord, files []string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		if !e.Type().IsRegular() {
			continue
		}
		raw, err := os.ReadFile(path)
		var r purgeRecord
		if err != nil || json.Unmarshal(raw, &r) != nil {
			continue
		}
		for _, p := range r.ProjectPaths {
			if filepath.Clean(p) == project {
				recs = append(recs, r)
				files = append(files, path)
				break
			}
		}
	}
	return recs, files
}

// purgeRecordSessions lists the session ids the records keep for
// project. An id is a file name elsewhere, so one with a separator or
// a dot path is dropped.
func purgeRecordSessions(dir, project string) []string {
	var ids []string
	recs, _ := purgeRecords(dir, project)
	for _, r := range recs {
		for _, id := range r.SessionIDs {
			if id == "" || id == "." || id == ".." || strings.ContainsAny(id, `/\`) {
				continue
			}
			ids = append(ids, id)
		}
	}
	return ids
}

// writePurgeRecord replaces the records of the project with rec.
func writePurgeRecord(dir string, rec purgeRecord) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	dropPurgeRecords(dir, rec.ProjectPaths[0])
	sum := sha256.Sum256([]byte(rec.ProjectPaths[0]))
	return os.WriteFile(filepath.Join(dir, hex.EncodeToString(sum[:])), raw, 0o600)
}

// dropPurgeRecords removes the records that name project.
func dropPurgeRecords(dir, project string) {
	_, files := purgeRecords(dir, project)
	for _, f := range files {
		_ = os.Remove(f)
	}
}

// pickProject asks which project to purge: the current folder first,
// marked, then the projects of ~/.sxh.json in the file's order (Claude
// Code 2.1.358, `claude purge` without a path).
func pickProject(tty *askTerminal, cwd string, known []string) (string, bool) {
	rows := []selectRow{{label: cwd, note: "current directory", current: true}}
	paths := []string{cwd}
	for _, k := range known {
		if filepath.Clean(k) == cwd {
			continue
		}
		rows = append(rows, selectRow{label: k, note: " "})
		paths = append(paths, filepath.Clean(k))
	}
	title := "Delete data for which project?"
	if tty.color {
		title = "\x1b[1m" + title + "\x1b[0m"
	}
	fmt.Fprintf(tty.screen, "\n%s\n\n", title)
	n, ok := tty.ask(rows, 0)
	fmt.Fprintln(tty.screen)
	if !ok {
		return "", false
	}
	return paths[n], true
}

// globalProjectsInOrder lists the keys of ~/.sxh.json "projects" as the
// file has them.
func globalProjectsInOrder(path string) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc struct {
		Projects json.RawMessage `json:"projects"`
	}
	if json.Unmarshal(data, &doc) != nil || len(doc.Projects) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(doc.Projects))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil
	}
	var keys []string
	for dec.More() {
		t, err := dec.Token()
		k, ok := t.(string)
		if err != nil || !ok {
			return keys
		}
		keys = append(keys, k)
		var skip json.RawMessage
		if dec.Decode(&skip) != nil {
			return keys
		}
	}
	return keys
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
