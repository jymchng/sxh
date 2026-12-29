package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/sxh-io/sxh/pkg/client"
)

// Messaging (MSG-21), memory and instructions (MEM-17) subcommands.
// Each one is a func over a connected client and an output writer, so
// tests drive them against a real daemon without os.Exit.

type subcmd func(ctx context.Context, c *client.Client, w io.Writer, args []string) error

// errSubUsage asks the caller to print the usage line and exit 2.
type errSubUsage string

func (e errSubUsage) Error() string { return string(e) }

const (
	messageUsage      = "usage: sxh message send [--from <session>] <to> <text> | sxh message list [--sent] [--state <s>] <session>"
	peersUsage        = "usage: sxh peers [--session <session>] [--all]"
	memoryUsage       = "usage: sxh memory list|show|search|save|edit|forget|export|import [--session <session>] ..."
	instructionsUsage = "usage: sxh instructions show [--session <session>]"
)

// resolveSession finds a session by id, name or handle; "" means the
// most recent primary session of the current directory's workspace.
func resolveSession(ctx context.Context, c *client.Client, ref string) (*client.Session, error) {
	if ref == "" {
		wd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		list, err := c.SessionList(ctx, client.SessionListOptions{WorkspacePath: wd, Kind: "primary"})
		if err != nil {
			return nil, err
		}
		for i := range list {
			if list[i].Status != "ARCHIVED" {
				return &list[i], nil
			}
		}
		return nil, fmt.Errorf("no session in %s (pass --session <id or name>)", wd)
	}
	if s, err := c.SessionGet(ctx, ref); err == nil {
		return s, nil
	}
	list, err := c.SessionList(ctx, client.SessionListOptions{})
	if err != nil {
		return nil, err
	}
	var found []client.Session
	for _, s := range list {
		if strings.EqualFold(s.Name, ref) || strings.EqualFold(s.Metadata["handle"], strings.TrimPrefix(ref, "@")) {
			found = append(found, s)
		}
	}
	switch len(found) {
	case 0:
		return nil, fmt.Errorf("no session named %q", ref)
	case 1:
		return &found[0], nil
	}
	ids := make([]string, len(found))
	for i, s := range found {
		ids[i] = s.ID
	}
	return nil, fmt.Errorf("%q names %d sessions (%s); pass an id", ref, len(found), strings.Join(ids, ", "))
}

func label(s *client.Session) string {
	if s.Name != "" {
		return s.Name + " (" + s.ID + ")"
	}
	return s.ID
}

// messageCmd: `sxh message send|list`.
func messageCmd(ctx context.Context, c *client.Client, w io.Writer, args []string) error {
	if len(args) == 0 {
		return errSubUsage(messageUsage)
	}
	fs := flag.NewFlagSet("message "+args[0], flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	switch args[0] {
	case "send":
		from := fs.String("from", "", "sending session (default: none, a message from you)")
		if err := fs.Parse(args[1:]); err != nil || fs.NArg() < 2 {
			return errSubUsage(messageUsage)
		}
		to, err := resolveSession(ctx, c, fs.Arg(0))
		if err != nil {
			return err
		}
		// Controller on the sender (from) or, for a relay from you, on
		// the recipient (docs/protocol/messaging.md §3.1).
		o := client.SendMessageOptions{}
		speaker := to.ID
		if *from != "" {
			fr, err := resolveSession(ctx, c, *from)
			if err != nil {
				return err
			}
			o.FromSessionID, speaker = fr.ID, fr.ID
		}
		if _, err := c.SessionAttach(ctx, speaker, "controller"); err != nil {
			return fmt.Errorf("attach %s as controller: %w", speaker, err)
		}
		res, err := c.SendMessage(ctx, to.ID, strings.Join(fs.Args()[1:], " "), o)
		if err != nil {
			if reason, ok := client.MessageRefusal(err); ok {
				return fmt.Errorf("message refused: %s", reason)
			}
			return err
		}
		fmt.Fprintf(w, "sent %s to %s: %s\n", res.MessageID, label(to), strings.ReplaceAll(res.Outcome, "_", " "))
		return nil
	case "list":
		sent := fs.Bool("sent", false, "list the messages the session sent")
		st := fs.String("state", "", "pending|delivered|failed|refused|expired|cancelled")
		asJSON := fs.Bool("json", false, "print JSON")
		if err := fs.Parse(args[1:]); err != nil || fs.NArg() > 1 {
			return errSubUsage(messageUsage)
		}
		s, err := resolveSession(ctx, c, fs.Arg(0))
		if err != nil {
			return err
		}
		o := client.MessagesOptions{State: *st}
		if *sent {
			o.Direction = "sent"
		}
		res, err := c.SessionMessages(ctx, s.ID, o)
		if err != nil {
			return err
		}
		if *asJSON {
			return writeJSON(w, res)
		}
		if len(res.Messages) == 0 {
			fmt.Fprintf(w, "no messages for %s\n", label(s))
			return nil
		}
		for _, m := range res.Messages {
			who := m.FromLabel
			if who == "" {
				who = m.FromSessionID
			}
			if who == "" {
				who = "you"
			}
			if *sent {
				who = "to " + m.ToSessionID
			}
			fmt.Fprintf(w, "%s  %-9s  %s  %s: %s\n", m.CreatedAt.Local().Format("2006-01-02 15:04"), m.State, m.MessageID, who, firstLine(m.Text))
		}
		if res.QueuedMessages > 0 {
			fmt.Fprintf(w, "%d waiting for delivery\n", res.QueuedMessages)
		}
		return nil
	}
	return errSubUsage(messageUsage)
}

// peersCmd: `sxh peers`.
func peersCmd(ctx context.Context, c *client.Client, w io.Writer, args []string) error {
	fs := flag.NewFlagSet("peers", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	sess := fs.String("session", "", "session to list the peers of (default: this workspace's latest)")
	all := fs.Bool("all", false, "also list live sessions outside the session's reach")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		return errSubUsage(peersUsage)
	}
	s, err := resolveSession(ctx, c, *sess)
	if err != nil {
		return err
	}
	scope := ""
	if *all {
		scope = "all"
	}
	p, err := c.SessionPeersScoped(ctx, s.ID, scope)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(w, p)
	}
	fmt.Fprintf(w, "peers of %s\n", label(s))
	seen := map[string]bool{p.Self.SessionID: true}
	row := func(rel string, x client.Peer) {
		if seen[x.SessionID] {
			return
		}
		seen[x.SessionID] = true
		if rel == "" {
			rel = x.Relation
		}
		name := x.Name
		if x.Handle != "" {
			name += " @" + x.Handle
		}
		line := fmt.Sprintf("  %-8s  %s  %s  %s", rel, x.SessionID, name, strings.ToLower(x.Status))
		if x.QueuedMessages > 0 {
			line += fmt.Sprintf("  %d queued", x.QueuedMessages)
		}
		fmt.Fprintln(w, strings.TrimRight(line, " "))
	}
	if p.Parent != nil {
		row("parent", *p.Parent)
	}
	for _, group := range [][]client.Peer{p.Children, p.Siblings, p.Tree, p.Peers, p.Sessions} {
		for _, x := range group {
			row("", x)
		}
	}
	if len(seen) == 1 {
		fmt.Fprintln(w, "  (none)")
	}
	return nil
}

// memoryCmd: `sxh memory ...` over memory.list/get/put/delete/remember.
func memoryCmd(ctx context.Context, c *client.Client, w io.Writer, args []string) error {
	if len(args) == 0 {
		return errSubUsage(memoryUsage)
	}
	sub := args[0]
	fs := flag.NewFlagSet("memory "+sub, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	sess := fs.String("session", "", "session whose workspace's memory to use (default: this workspace's latest)")
	scope := fs.String("scope", "", "project|user (default: project, or both when reading)")
	typ := fs.String("type", "", "save: user|feedback|project|reference")
	asJSON := fs.Bool("json", false, "list: print JSON")
	if err := fs.Parse(args[1:]); err != nil {
		return errSubUsage(memoryUsage)
	}
	switch sub {
	case "restore", "verify":
		return fmt.Errorf("memory %s: sxh-daemon keeps no memory revisions yet", sub)
	case "list", "show", "search", "save", "edit", "forget", "export", "import":
	default:
		return errSubUsage(memoryUsage)
	}
	s, err := resolveSession(ctx, c, *sess)
	if err != nil {
		return err
	}
	if sub == "save" || sub == "edit" || sub == "forget" || sub == "import" {
		if _, err := c.SessionAttach(ctx, s.ID, "controller"); err != nil {
			return fmt.Errorf("attach %s as controller: %w", s.ID, err)
		}
	}
	inScope := func(e client.MemoryEntry) bool { return *scope == "" || e.Scope == *scope }
	wantScope := *scope
	if wantScope == "" {
		wantScope = "project"
	}
	switch sub {
	case "list":
		l, err := c.MemoryList(ctx, s.ID)
		if err != nil {
			return err
		}
		if *asJSON {
			return writeJSON(w, l)
		}
		n := 0
		for _, e := range l.Entries {
			if inScope(e) {
				fmt.Fprintf(w, "%-7s  %s  %6d B  %s\n", e.Scope, e.Path, e.Bytes, e.ModifiedAt.Local().Format("2006-01-02 15:04"))
				n++
			}
		}
		if n == 0 {
			fmt.Fprintln(w, "no memory files")
		}
	case "show":
		if fs.NArg() != 1 {
			return errSubUsage("usage: sxh memory show [--scope project|user] <path>")
		}
		f, err := c.MemoryGet(ctx, s.ID, wantScope, fs.Arg(0))
		if err != nil {
			return err
		}
		_, err = io.WriteString(w, f.Content)
		return err
	case "search":
		if fs.NArg() == 0 {
			return errSubUsage("usage: sxh memory search [--scope project|user] <text>")
		}
		q := strings.ToLower(strings.Join(fs.Args(), " "))
		l, err := c.MemoryList(ctx, s.ID)
		if err != nil {
			return err
		}
		hits := 0
		for _, e := range l.Entries {
			if !inScope(e) {
				continue
			}
			f, err := c.MemoryGet(ctx, s.ID, e.Scope, e.Path)
			if err != nil {
				continue
			}
			for i, line := range strings.Split(f.Content, "\n") {
				if strings.Contains(strings.ToLower(line), q) {
					fmt.Fprintf(w, "%s:%s:%d: %s\n", e.Scope, e.Path, i+1, strings.TrimSpace(line))
					hits++
				}
			}
		}
		if hits == 0 {
			return fmt.Errorf("no memory matches %q", q)
		}
	case "save":
		if fs.NArg() == 0 {
			return errSubUsage("usage: sxh memory save [--scope project|user] [--type t] <text>")
		}
		r, err := c.MemoryRememberWith(ctx, s.ID, strings.Join(fs.Args(), " "), client.MemoryRememberOptions{Scope: *scope, Type: *typ})
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "saved to %s:%s\n", r.Scope, r.Path)
		for _, d := range r.NearDuplicates {
			fmt.Fprintf(w, "similar: %s\n", d)
		}
	case "edit":
		if fs.NArg() != 1 {
			return errSubUsage("usage: sxh memory edit [--scope project|user] <path>")
		}
		path := fs.Arg(0)
		old := ""
		if f, err := c.MemoryGet(ctx, s.ID, wantScope, path); err == nil {
			old = f.Content
		}
		got, err := editText(old, filepath.Base(path))
		if err != nil {
			return err
		}
		if got == old {
			fmt.Fprintln(w, "no change")
			return nil
		}
		if _, err := c.MemoryPut(ctx, s.ID, wantScope, path, got, false); err != nil {
			return err
		}
		fmt.Fprintf(w, "saved %s:%s\n", wantScope, path)
	case "forget":
		if fs.NArg() != 1 {
			return errSubUsage("usage: sxh memory forget [--scope project|user] <path>")
		}
		del, err := c.MemoryDelete(ctx, s.ID, wantScope, fs.Arg(0))
		if err != nil {
			return err
		}
		for _, p := range del {
			fmt.Fprintf(w, "deleted %s:%s\n", wantScope, p)
		}
	case "export":
		l, err := c.MemoryList(ctx, s.ID)
		if err != nil {
			return err
		}
		out := memoryExport{Version: 1, Session: s.ID, Exported: time.Now().UTC()}
		for _, e := range l.Entries {
			if !inScope(e) {
				continue
			}
			f, err := c.MemoryGet(ctx, s.ID, e.Scope, e.Path)
			if err != nil {
				return err
			}
			out.Files = append(out.Files, memoryExportFile{Scope: f.Scope, Path: f.Path, Content: f.Content})
		}
		return writeJSON(w, out)
	case "import":
		if fs.NArg() != 1 {
			return errSubUsage("usage: sxh memory import [--scope project|user] <file.json|->")
		}
		var raw []byte
		if fs.Arg(0) == "-" {
			raw, err = io.ReadAll(os.Stdin)
		} else {
			raw, err = os.ReadFile(fs.Arg(0))
		}
		if err != nil {
			return err
		}
		var in memoryExport
		if err := json.Unmarshal(raw, &in); err != nil {
			return fmt.Errorf("import: %w", err)
		}
		n := 0
		for _, f := range in.Files {
			sc := f.Scope
			if *scope != "" {
				sc = *scope
			}
			if _, err := c.MemoryPut(ctx, s.ID, sc, f.Path, f.Content, false); err != nil {
				return fmt.Errorf("import %s:%s: %w", sc, f.Path, err)
			}
			n++
		}
		fmt.Fprintf(w, "imported %d files\n", n)
	}
	return nil
}

type memoryExport struct {
	Version  int                `json:"version"`
	Session  string             `json:"session_id"`
	Exported time.Time          `json:"exported_at"`
	Files    []memoryExportFile `json:"files"`
}

type memoryExportFile struct {
	Scope   string `json:"scope"`
	Path    string `json:"path"`
	Content string `json:"content"`
}

// instructionsCmd: `sxh instructions show`.
func instructionsCmd(ctx context.Context, c *client.Client, w io.Writer, args []string) error {
	if len(args) == 0 || args[0] != "show" {
		return errSubUsage(instructionsUsage)
	}
	fs := flag.NewFlagSet("instructions show", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	sess := fs.String("session", "", "session (default: this workspace's latest)")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() > 0 {
		return errSubUsage(instructionsUsage)
	}
	s, err := resolveSession(ctx, c, *sess)
	if err != nil {
		return err
	}
	in, err := c.InstructionsList(ctx, s.ID)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(w, in)
	}
	raw, _ := json.Marshal(in.Files)
	var files []map[string]any
	_ = json.Unmarshal(raw, &files)
	for _, f := range files {
		fmt.Fprintf(w, "%v  %v  %v B\n", f["scope"], f["path"], f["bytes"])
	}
	if len(files) == 0 {
		fmt.Fprintln(w, "no instruction files")
	}
	if in.BudgetBytes > 0 {
		fmt.Fprintf(w, "%d of %d bytes\n", in.TotalBytes, in.BudgetBytes)
	} else {
		fmt.Fprintf(w, "%d bytes\n", in.TotalBytes)
	}
	return nil
}

// editText opens text in $VISUAL/$EDITOR and returns the result.
func editText(text, name string) (string, error) {
	ed := os.Getenv("VISUAL")
	if ed == "" {
		ed = os.Getenv("EDITOR")
	}
	if ed == "" {
		ed = "vi"
	}
	dir, err := os.MkdirTemp("", "sxh-memory-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		return "", err
	}
	cmd := exec.Command("sh", "-c", ed+` "$1"`, "sh", path)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("editor: %w", err)
	}
	b, err := os.ReadFile(path)
	return string(b), err
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i] + " …"
	}
	return s
}

// runSub runs a client subcommand for Run: usage errors exit 2, other
// errors 1.
func runSub(ctx context.Context, c *client.Client, fn subcmd, args []string) int {
	err := fn(ctx, c, os.Stdout, args)
	var u errSubUsage
	switch {
	case err == nil:
		return 0
	case errors.As(err, &u):
		fmt.Fprintln(os.Stderr, string(u))
		return 2
	default:
		fmt.Fprintln(os.Stderr, "sxh:", err)
		return 1
	}
}
