package cli

import (
	"bytes"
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
	"text/tabwriter"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/pkg/client"
)

// `sxh profile …`: settings profiles (docs/config.md, "Profiles"). Every
// verb is a profiles.* call: sxh-daemon reads, validates and writes the
// profile files, never this command.
//
// Writing a profile needs the approver role on a session of the
// workspace. Without --session the command creates a short-lived session
// for the call and deletes it afterwards.

const profileUsage = `usage:
  sxh profile list   [--workspace DIR] [--json]
  sxh profile show   <name> [--scope user|project] [--effective] [--json]
  sxh profile create <name> [--scope user|project] [--description TEXT] [--from-current] [--session ID] [--force]
  sxh profile edit   <name> [--scope user|project] [--session ID]
  sxh profile delete <name> [--scope user|project] [--session ID]

A profile is a named settings file. Start a session with one: sxh --profile <name>
`

func init() { Commands = append(Commands, "profile") }

// errUsage asks for the usage text and exit status 2.
var errUsage = errors.New("usage")

func profileCmd(ctx context.Context, cfg *config.Config, args []string) int {
	if len(args) == 0 || args[0] == "" || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(os.Stderr, profileUsage)
		return 2
	}
	c, err := client.DialUnix(ctx, cfg.Socket.Path, client.Options{
		Token: os.Getenv("SXH_AUTH_TOKEN"), ClientID: fmt.Sprintf("sxh-profile-%d", os.Getpid()),
	})
	if err != nil {
		fatal("connect: %v (is the daemon running? `sxh daemon start`)", err)
	}
	defer c.Close()
	cwd, _ := os.Getwd()
	err = runProfile(ctx, c, cwd, args, os.Stdin, os.Stdout, os.Stderr)
	switch {
	case errors.Is(err, errUsage):
		fmt.Fprint(os.Stderr, profileUsage)
		return 2
	case err != nil:
		fmt.Fprintln(os.Stderr, "sxh: profile:", err)
		return 1
	}
	return 0
}

// profileFlags are the flags the verbs share.
type profileFlags struct {
	workspace, scope, session, description string
	asJSON, effective, fromCurrent, force  bool
}

// parseProfileArgs accepts flags before and after the profile name.
func parseProfileArgs(verb string, args []string, stderr io.Writer) (profileFlags, []string, error) {
	var f profileFlags
	fs := flag.NewFlagSet("profile "+verb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {}
	fs.StringVar(&f.workspace, "workspace", "", "workspace directory (default: the current directory)")
	fs.StringVar(&f.scope, "scope", "", "user or project")
	fs.StringVar(&f.session, "session", "", "session to act through (default: a temporary session)")
	fs.StringVar(&f.description, "description", "", "description shown in lists")
	fs.BoolVar(&f.asJSON, "json", false, "print JSON")
	fs.BoolVar(&f.effective, "effective", false, "also print the settings that result from the profile")
	fs.BoolVar(&f.fromCurrent, "from-current", false, "start from the configuration of a session (--session, else the latest of the workspace)")
	fs.BoolVar(&f.force, "force", false, "replace an existing profile")
	var rest []string
	for {
		if err := fs.Parse(args); err != nil {
			return f, nil, errUsage
		}
		if fs.NArg() == 0 {
			break
		}
		rest, args = append(rest, fs.Arg(0)), fs.Args()[1:]
	}
	if f.scope != "" && f.scope != "user" && f.scope != "project" {
		return f, nil, fmt.Errorf("--scope must be user or project")
	}
	return f, rest, nil
}

func runProfile(ctx context.Context, c *client.Client, cwd string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	verb := args[0]
	f, rest, err := parseProfileArgs(verb, args[1:], stderr)
	if err != nil {
		return err
	}
	ws := f.workspace
	if ws == "" {
		ws = cwd
	}
	if ws, err = filepath.Abs(ws); err != nil {
		return err
	}
	name := ""
	switch verb {
	case "list":
		if len(rest) != 0 {
			return errUsage
		}
	case "show", "create", "edit", "delete":
		if len(rest) != 1 {
			return errUsage
		}
		name = rest[0]
	default:
		return errUsage
	}
	p := &profileRun{ctx: ctx, c: c, ws: ws, f: f, stdin: stdin, stdout: stdout, stderr: stderr}
	defer p.cleanup()
	switch verb {
	case "list":
		return p.list()
	case "show":
		return p.show(name)
	case "create":
		return p.create(name)
	case "edit":
		return p.edit(name)
	}
	return p.delete(name)
}

type profileRun struct {
	ctx            context.Context
	c              *client.Client
	ws             string
	f              profileFlags
	stdin          io.Reader
	stdout, stderr io.Writer
	// sid is the session the writes go through; temp says this command
	// created it.
	sid  string
	temp bool
}

// session returns a session of the workspace on which this connection is
// approver: --session, else a temporary one.
func (p *profileRun) session() (string, error) {
	if p.sid != "" {
		return p.sid, nil
	}
	if p.f.session != "" {
		if _, err := p.c.SessionAttach(p.ctx, p.f.session, "approver"); err != nil {
			return "", fmt.Errorf("attach to session %s as approver: %w", p.f.session, err)
		}
		p.sid = p.f.session
		return p.sid, nil
	}
	// A command cannot show the trust dialog: the temporary session is
	// created without a decision and the workspace stays untrusted (its
	// project profiles then stay out of reach, error -32006).
	sess, err := p.c.SessionCreateWith(p.ctx, client.CreateOptions{Name: "sxh profile", WorkspacePath: p.ws, Untrusted: "allow"})
	if err != nil {
		return "", fmt.Errorf("create a session for the change: %w", err)
	}
	p.sid, p.temp = sess.ID, true
	if _, err := p.c.SessionAttach(p.ctx, p.sid, "admin"); err != nil {
		if _, err2 := p.c.SessionAttach(p.ctx, p.sid, "approver"); err2 != nil {
			return "", fmt.Errorf("the approver role is needed to change profiles: %w", err2)
		}
	}
	return p.sid, nil
}

// cleanup removes the temporary session.
func (p *profileRun) cleanup() {
	if !p.temp || p.sid == "" {
		return
	}
	ctx := context.WithoutCancel(p.ctx)
	// Only archived sessions can be deleted; both need the admin role.
	// Without it the empty session stays, archived or not.
	if err := p.c.Do(ctx, "session.archive", map[string]any{"session_id": p.sid}, nil); err == nil {
		_ = p.c.Do(ctx, "session.delete", map[string]any{"session_id": p.sid}, nil)
	}
	p.temp = false
}

func (p *profileRun) printJSON(v any) error {
	enc := json.NewEncoder(p.stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func (p *profileRun) list() error {
	l, err := p.c.ProfilesListWorkspace(p.ctx, p.ws)
	if err != nil {
		return err
	}
	if p.f.asJSON {
		return p.printJSON(l)
	}
	if len(l.Profiles) == 0 {
		fmt.Fprintf(p.stdout, "No profiles. Create one with: sxh profile create <name>\nUser profiles: %s\n", l.UserDir)
		return nil
	}
	tw := tabwriter.NewWriter(p.stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tSCOPE\tSTATE\tDESCRIPTION")
	for _, pr := range l.Profiles {
		var state []string
		if pr.Name == l.Default && !pr.Shadowed && pr.Skipped == "" {
			state = append(state, "default")
		}
		if !pr.Valid {
			state = append(state, "invalid")
		}
		if pr.Shadowed {
			state = append(state, "shadowed")
		}
		if pr.Skipped != "" {
			state = append(state, pr.Skipped)
		}
		if len(state) == 0 {
			state = []string{"ok"}
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", pr.Name, pr.Scope, strings.Join(state, ", "), oneLine(pr.Description))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	for _, pr := range l.Profiles {
		if !pr.Valid {
			fmt.Fprintf(p.stdout, "\n%s (%s): %s\n", pr.Name, pr.Scope, pr.Error)
		}
	}
	if !l.Trusted && l.ProjectDir != "" {
		for _, pr := range l.Profiles {
			if pr.Scope == "project" {
				fmt.Fprintln(p.stdout, "\nProject profiles load only after the workspace is trusted.")
				break
			}
		}
	}
	return nil
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func (p *profileRun) show(name string) error {
	d, err := p.c.ProfilesGetWorkspace(p.ctx, p.ws, name, p.f.scope)
	if err != nil {
		return err
	}
	if p.f.asJSON {
		if !p.f.effective {
			d.Effective = nil
		}
		return p.printJSON(d)
	}
	fmt.Fprintf(p.stdout, "# %s (%s profile) %s\n", d.Profile.Name, d.Profile.Scope, d.Profile.Path)
	if d.Redacted {
		fmt.Fprintln(p.stdout, "# env values are hidden on this connection")
	}
	fmt.Fprintln(p.stdout, strings.TrimRight(d.Text, "\n"))
	for _, diag := range d.Diagnostics {
		fmt.Fprintf(p.stdout, "# %s: %s", diag.Severity, diag.Message)
		if diag.Key != "" {
			fmt.Fprintf(p.stdout, " (%s", diag.Key)
			if diag.Line > 0 {
				fmt.Fprintf(p.stdout, ", line %d", diag.Line)
			}
			fmt.Fprint(p.stdout, ")")
		}
		fmt.Fprintln(p.stdout)
	}
	if p.f.effective && d.Effective != nil {
		fmt.Fprintln(p.stdout, "\n# Settings with this profile active (value, source):")
		tw := tabwriter.NewWriter(p.stdout, 0, 4, 2, ' ', 0)
		for _, e := range d.Effective.Settings {
			if !e.Set {
				continue
			}
			src := e.Scope
			if src == "" {
				seen := map[string]bool{}
				var scopes []string
				for _, it := range e.Items {
					if !seen[it.Scope] {
						seen[it.Scope] = true
						scopes = append(scopes, it.Scope)
					}
				}
				src = strings.Join(scopes, "+")
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\n", e.Key, string(e.Value), src)
		}
		return tw.Flush()
	}
	return nil
}

// exists reports whether the profile file exists in the scope.
func (p *profileRun) exists(name, scope string) (bool, error) {
	_, err := p.c.ProfilesGetWorkspace(p.ctx, p.ws, name, scope)
	switch {
	case err == nil:
		return true, nil
	case client.IsNotFound(err):
		return false, nil
	}
	return false, err
}

func (p *profileRun) create(name string) error {
	scope := p.f.scope
	if scope == "" {
		scope = "user"
	}
	if !p.f.force {
		if yes, err := p.exists(name, scope); err != nil {
			return err
		} else if yes {
			return fmt.Errorf("%s profile %q exists (edit it with `sxh profile edit %s`, or replace it with --force)", scope, name, name)
		}
	}
	content := map[string]any{}
	if p.f.fromCurrent {
		from, err := p.currentSettings()
		if err != nil {
			return err
		}
		content = from
	}
	if p.f.description != "" {
		content["description"] = p.f.description
	}
	sid, err := p.session()
	if err != nil {
		return err
	}
	res, err := p.c.ProfilesSave(p.ctx, sid, name, scope, content)
	if err != nil {
		return err
	}
	fmt.Fprintf(p.stdout, "Created %s profile %s: %s\nEdit it with: sxh profile edit %s    Use it with: sxh --profile %s\n", scope, name, res.Profile.Path, name, name)
	return nil
}

// currentSettings turns the configuration of a session into profile
// content: its model, effort, permission mode and output style, on top
// of its own session settings (--settings).
func (p *profileRun) currentSettings() (map[string]any, error) {
	id := p.f.session
	if id == "" {
		list, err := p.c.SessionList(p.ctx, client.SessionListOptions{WorkspacePath: p.ws, Kind: "primary", Limit: 50})
		if err != nil {
			return nil, err
		}
		for _, s := range list {
			if !strings.EqualFold(s.Status, "ARCHIVED") {
				id = s.ID
				break
			}
		}
		if id == "" {
			return nil, fmt.Errorf("--from-current: no session in %s (name one with --session)", p.ws)
		}
	}
	if _, err := p.c.SessionAttach(p.ctx, id, "approver"); err != nil {
		return nil, fmt.Errorf("--from-current: attach to session %s as approver: %w", id, err)
	}
	view, err := p.c.SettingsGet(p.ctx, id)
	if err != nil {
		return nil, err
	}
	sess, err := p.c.SessionGet(p.ctx, id)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	perms := map[string]any{}
	// The session's own settings object, read through settings.get (the
	// session record hides env values).
	for _, e := range view.Settings {
		raw, ok := e.ByScope["flag"]
		if !ok || e.Redacted {
			continue
		}
		if sub, isPerm := strings.CutPrefix(e.Key, "permissions."); isPerm {
			perms[sub] = raw
		} else {
			out[e.Key] = raw
		}
	}
	for cfgKey, key := range map[string]string{"model": "model", "effort": "effortLevel", "output_style": "outputStyle"} {
		if v := sess.Config[cfgKey]; v != "" {
			out[key] = v
		}
	}
	if v := sess.Config["permission_mode"]; v != "" && v != "bypassPermissions" {
		perms["defaultMode"] = v
	}
	if len(perms) > 0 {
		out["permissions"] = perms
	}
	fmt.Fprintf(p.stderr, "Taking the configuration of session %s (%s)\n", sess.ID, oneLine(sess.Name))
	return out, nil
}

// resolve finds the profile to change: the given scope, else as a
// session resolves the name.
func (p *profileRun) resolve(name, sid string) (*client.ProfileDetail, error) {
	return p.c.ProfilesGet(p.ctx, sid, name, p.f.scope)
}

func (p *profileRun) delete(name string) error {
	sid, err := p.session()
	if err != nil {
		return err
	}
	d, err := p.resolve(name, sid)
	if err != nil {
		return err
	}
	if err := p.c.ProfilesDelete(p.ctx, sid, name, d.Profile.Scope); err != nil {
		return err
	}
	fmt.Fprintf(p.stdout, "Deleted %s profile %s: %s\n", d.Profile.Scope, name, d.Profile.Path)
	return nil
}

// editorCommand is the user's editor: $VISUAL, $EDITOR, then vi.
func editorCommand() string {
	for _, k := range []string{"VISUAL", "EDITOR"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return "vi"
}

func (p *profileRun) edit(name string) error {
	sid, err := p.session()
	if err != nil {
		return err
	}
	d, err := p.resolve(name, sid)
	if err != nil {
		return err
	}
	if d.Redacted {
		// Saving the text back would replace the real values.
		return fmt.Errorf("this connection may not read the profile's env values, so it cannot edit it")
	}
	dir, err := os.MkdirTemp("", "sxh-profile-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	tmp := filepath.Join(dir, name+".json")
	if err := os.WriteFile(tmp, []byte(d.Text), 0o600); err != nil {
		return err
	}
	for {
		cmd := exec.CommandContext(p.ctx, "sh", "-c", editorCommand()+` "$1"`, "sxh-profile-edit", tmp)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = p.stdin, p.stdout, p.stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("editor: %w (set $VISUAL or $EDITOR)", err)
		}
		edited, err := os.ReadFile(tmp)
		if err != nil {
			return err
		}
		if bytes.Equal(bytes.TrimSpace(edited), bytes.TrimSpace([]byte(d.Text))) {
			fmt.Fprintln(p.stdout, "No changes.")
			return nil
		}
		var obj json.RawMessage
		saveErr := json.Unmarshal(edited, &obj)
		if saveErr == nil {
			_, saveErr = p.c.ProfilesSave(p.ctx, sid, name, d.Profile.Scope, obj)
		}
		if saveErr == nil {
			fmt.Fprintf(p.stdout, "Saved %s profile %s: %s\n", d.Profile.Scope, name, d.Profile.Path)
			return nil
		}
		fmt.Fprintf(p.stderr, "sxh: profile: not saved: %v\nEdit again? [Y/n] ", saveErr)
		var answer string
		_, scanErr := fmt.Fscanln(p.stdin, &answer)
		if a := strings.ToLower(strings.TrimSpace(answer)); a == "n" || a == "no" || errors.Is(scanErr, io.EOF) {
			return errors.New("not saved")
		}
	}
}
