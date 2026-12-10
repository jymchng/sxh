package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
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

// purgeItem is one thing purge deletes.
type purgeItem struct {
	kind, path string
	del        func() error
}

func (it purgeItem) String() string { return it.kind + ":    " + it.path }

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

// purgeDial connects to the daemon (replaced in tests).
var purgeDial = func(ctx context.Context) (*client.Client, error) { return connect(ctx) }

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
	sessions := map[string]bool{}

	// The daemon's sessions of the project.
	if c, err := purgeDial(ctx); err == nil {
		defer c.Close()
		list, err := c.SessionList(ctx, client.SessionListOptions{WorkspacePath: project})
		if err != nil {
			warnings = append(warnings, "the sessions of sxh-daemon were not checked: "+err.Error())
		}
		for _, s := range list {
			if !all && filepath.Clean(s.WorkspacePath) != project {
				continue
			}
			id := s.ID
			sessions[id] = true
			label := id
			if n := s.Metadata["name"]; n != "" {
				label += " (" + n + ")"
			}
			items = append(items, purgeItem{kind: "session", path: label, del: func() error {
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
	// output, project memory.
	var projectDirs []string
	if all {
		entries, _ := os.ReadDir(layout.Projects())
		for _, e := range entries {
			if e.IsDir() {
				projectDirs = append(projectDirs, filepath.Join(layout.Projects(), e.Name()))
			}
		}
	} else if dir := layout.Project(project); exists(dir) {
		projectDirs = append(projectDirs, dir)
	}
	for _, dir := range projectDirs {
		files, _ := os.ReadDir(dir)
		for _, f := range files {
			if id, ok := strings.CutSuffix(f.Name(), ".jsonl"); ok {
				sessions[id] = true
			}
		}
		items = append(items, fileItem("transcripts", dir))
	}
	ids := make([]string, 0, len(sessions))
	for id := range sessions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		for _, f := range []struct{ kind, path string }{
			{"tasks for session " + id, layout.Tasks(id)},
			{"todos for session " + id, layout.Todos(id)},
			{"plan for session " + id, layout.Plan(id)},
			{"file edit history for session " + id, layout.FileHistory(id)},
			{"hook environment for session " + id, layout.SessionEnv(id)},
			{"debug log for session " + id, layout.Join(sxhhome.DebugDir, id+".txt")},
		} {
			if exists(f.path) {
				items = append(items, fileItem(f.kind, f.path))
			}
		}
	}

	// Prompt history lines and the ~/.sxh.json entry.
	if n := historyCount(layout.History(), project); n > 0 {
		hist := layout.History()
		items = append(items, purgeItem{kind: "history", path: fmt.Sprintf("%d prompt(s) typed in %s", n, projectWord(project)),
			del: func() error { return filterHistory(hist, project) }})
	}
	global := layout.GlobalFile()
	for _, key := range globalProjects(global, project) {
		key := key
		items = append(items, purgeItem{kind: "config", path: fmt.Sprintf("projects[%q] in %s", key, global),
			del: func() error { return dropGlobalProject(global, key) }})
	}

	what := project
	if all {
		what = "all projects"
	}
	if len(items) == 0 {
		for _, m := range warnings {
			fmt.Fprintln(os.Stderr, "Warning: "+m)
		}
		if all {
			fmt.Fprintf(w, "No sxh project data found under %s.\n", layout.Root)
		} else {
			fmt.Fprintf(w, "No sxh project data found for %s under %s.\n", project, layout.Root)
		}
		return nil
	}
	fmt.Fprintf(w, "\nPurge plan for %s:\n\n", what)
	for _, it := range items {
		fmt.Fprintln(w, "  "+it.String())
	}
	if len(warnings) > 0 {
		fmt.Fprintln(w)
		for _, m := range warnings {
			fmt.Fprintln(w, "Warning: "+m)
		}
	}
	fmt.Fprintln(w, "\nPurging deletes data only on this computer.")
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
	var failed []string
	for _, it := range todo {
		if err := it.del(); err != nil {
			failed = append(failed, fmt.Sprintf("Could not delete %s \u2014 %v", it.path, err))
		}
	}
	if len(failed) > 0 {
		return plainf("Couldn't delete %d %s:\n  %s\nWhat could not be deleted is still on disk: fix the cause and run the command again, or delete those paths by hand.",
			len(failed), plural(len(failed), "item"), strings.Join(failed, "\n  "))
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

func projectWord(project string) string {
	if project == "" {
		return "every project"
	}
	return "this project"
}

func exists(path string) bool { _, err := os.Lstat(path); return err == nil }

func fileItem(kind, path string) purgeItem {
	return purgeItem{kind: kind, path: path, del: func() error { return os.RemoveAll(path) }}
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
