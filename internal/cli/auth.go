package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"

	"github.com/sxh-io/sxh/internal/cli/cmdline"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/credstore"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/pkg/client"
)

// `sxh auth set|remove|status`: the API keys sxh stores for providers,
// as Claude Code stores the key of its /login (docs/cli.md, "sxh auth").
// The key goes to the macOS Keychain, the secret service (secret-tool)
// or ~/.sxh/credentials.json (internal/credstore); sxh-daemon reads it
// for each request (10 s cache), so neither command needs a restart.
// No value is ever printed: status shows a short hash at most.

// keyStore opens the store (tests replace it).
var keyStore = credstore.Open

// sessionGetenv is os.Getenv for insideSession (tests).
var sessionGetenv = os.Getenv

// insideSession reports whether this command runs inside an sxh (or
// Claude Code) session: a command the model ran, or one a person runs
// from a session's shell. Such a shell's environment is the session's,
// which may hold a project's keys from its settings env, and what it
// pipes may come from the model; so keys are neither stored nor carried
// to the daemon from there (security review 2026-12-11; as `sxh mcp
// add-json -` refuses stdin there).
func insideSession() bool {
	return sessionGetenv("SXH_SESSION_ID") != "" || sessionGetenv("SXHCODE") == "1" || sessionGetenv("CLAUDECODE") == "1"
}

// errInsideSession is the refusal of `sxh auth set|remove` there.
func errInsideSession(cmd string) error {
	return plainf("`sxh auth %s` is refused inside an sxh session: the session's commands must not change the keys sxh-daemon uses. Run it in your own terminal, outside sxh.", cmd)
}

// keyOriginOf is the origin a provider's key is sent to ("" when
// unknown or unparseable).
func keyOriginOf(cfg *config.Config, provider string) string {
	if cfg == nil {
		return ""
	}
	pc, ok := cfg.Providers.Registry[provider]
	if !ok {
		pc = config.ProviderConfig{Type: provider}
	}
	o, _ := pc.KeyOrigin(nil)
	return o
}

// readKey reads the key: a prompt that draws * for each character on a
// terminal, as Claude Code (OWN-102), else the whole standard input.
var readKey = func(in *os.File, out io.Writer, provider string) (string, error) {
	if term.IsTerminal(in.Fd()) {
		fmt.Fprintf(out, "API key for %s: ", provider)
		return readMaskedTerminal(in, out)
	}
	b, err := io.ReadAll(io.LimitReader(in, 64<<10))
	return string(b), err
}

func authSetCommand() *cmdline.Command {
	return &cmdline.Command{
		Name: "set", Summary: "Store a provider's API key (Keychain, secret service or ~/.sxh/credentials.json); the key is read from a prompt that shows * for each character, or from standard input when it is not a terminal (sxh only)",
		Args: []cmdline.Arg{{Name: "<provider>"}},
		Run: local(func(w io.Writer, p *cmdline.Parsed) error {
			return authSet(context.Background(), w, p.Args[0], os.Stdin)
		}),
	}
}

func authRemoveCommand() *cmdline.Command {
	return &cmdline.Command{
		Name: "remove", Summary: "Remove the API key stored for a provider (sxh only)",
		Args: []cmdline.Arg{{Name: "<provider>"}},
		Run:  local(func(w io.Writer, p *cmdline.Parsed) error { return authRemove(context.Background(), w, p.Args[0]) }),
	}
}

// knownProvider checks that name is a provider of the configuration (or
// one a stored key selects when none is configured).
func knownProvider(cfg *config.Config, name string) error {
	if err := credstore.ValidProvider(name); err != nil {
		return plain(err.Error())
	}
	if cfg == nil {
		return nil
	}
	if pc, ok := cfg.Providers.Registry[name]; ok {
		if pc.Type != "openai" && pc.Type != "anthropic" {
			return plainf("provider %q has type %s, which takes no API key", name, pc.Type)
		}
		return nil
	}
	if cfg.Providers.Detected && (name == "anthropic" || name == "openai") {
		return nil
	}
	var names []string
	for n, pc := range cfg.Providers.Registry {
		if pc.Type == "openai" || pc.Type == "anthropic" {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return plainf("no provider named %q is configured; with no provider configured, store a key for anthropic or openai", name)
	}
	return plainf("no provider named %q is configured (providers: %s)", name, strings.Join(names, ", "))
}

func authSet(ctx context.Context, w io.Writer, provider string, in *os.File) error {
	if insideSession() {
		return errInsideSession("set")
	}
	cfg, err := config.LoadRuntime("", nil)
	if err != nil || cfg == nil {
		// Without the settings sxh cannot tell where the key goes, and a
		// key bound to nothing would be sent wherever the provider later
		// points.
		return plainf("No key stored: the settings could not be loaded (%v), so sxh cannot bind the key to the provider's endpoint. Fix them (`sxh doctor` shows the error) and run `sxh auth set %s` again.", err, provider)
	}
	if err := knownProvider(cfg, provider); err != nil {
		return err
	}
	origin := keyOriginOf(cfg, provider)
	if origin == "" {
		return plainf("No key stored: the base URL of provider %s (%q) cannot be parsed, so sxh cannot bind the key to an endpoint, and requests would not send it. Correct baseUrl in the settings and run `sxh auth set %s` again.", provider, cfg.Providers.Registry[provider].BaseURLFrom(nil), provider)
	}
	raw, err := readKey(in, w, provider)
	if err != nil {
		return plainf("could not read the key: %v", err)
	}
	key, err := credstore.CleanKey(raw)
	if err != nil {
		return plain("No key stored: " + err.Error())
	}
	st := keyStore()
	backend, warning, err := st.Set(ctx, provider, key, origin)
	if err != nil {
		return plainf("The key was not stored: %v", err)
	}
	if warning != "" {
		fmt.Fprintln(w, "Warning: "+warning)
	}
	fmt.Fprintf(w, "Stored the API key for %s in %s · key %s\n", provider, storeLabel(backend), st.KeyID(key))
	fmt.Fprintf(w, "It is sent only to %s, the provider's base URL as configured now; a session's settings env that points the provider elsewhere does not get it.\n", origin)
	switch {
	case cfg != nil && cfg.Providers.Detected && cfg.Providers.Registry[provider].Type == "":
		// sxh-daemon looks for a first key every 10 s and restarts
		// itself onto it once no turn runs (OWN-101).
		fmt.Fprintln(w, "No provider is configured yet: sxh-daemon selects "+provider+" within 10 seconds (it restarts itself once no turn is running; `sxh daemon restart` does it now).")
	default:
		fmt.Fprintln(w, "sxh-daemon uses it within 10 seconds; no restart is needed.")
	}
	if cfg != nil {
		if pc, ok := cfg.Providers.Registry[provider]; ok {
			if pc.APIKeyHelper != "" {
				fmt.Fprintln(w, "Note: the provider's apiKeyHelper wins over the stored key.")
			} else if pc.APIKeyEnv != "" {
				fmt.Fprintf(w, "Note: $%s wins over the stored key wherever it is set (sxh-daemon's environment, a session's settings env); see `sxh auth status`.\n", pc.APIKeyEnv)
			}
		}
	}
	return nil
}

func authRemove(ctx context.Context, w io.Writer, provider string) error {
	if insideSession() {
		return errInsideSession("remove")
	}
	if err := credstore.ValidProvider(provider); err != nil {
		return plain(err.Error())
	}
	removed, err := keyStore().Delete(ctx, provider)
	if err != nil {
		return plainf("The key was not removed: %v", err)
	}
	if !removed {
		fmt.Fprintf(w, "No API key is stored for %s.\n", provider)
		return nil
	}
	fmt.Fprintf(w, "Removed the API key stored for %s. sxh-daemon stops using it within 10 seconds.\n", provider)
	return nil
}

// storeLabel names a backend for people.
func storeLabel(backend string) string {
	switch backend {
	case credstore.NameKeychain:
		return "the macOS Keychain"
	case credstore.NameSecretTool:
		return "the secret service (secret-tool)"
	case credstore.NameFile:
		return credstore.FilePath() + " (mode 0600)"
	}
	return backend
}

// keyRow is one provider of `sxh auth status` and `sxh doctor`.
type keyRow struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Default bool   `json:"default,omitempty"`
	// Source is where sxh-daemon takes the key from: headers, env,
	// helper, stored or none.
	Source string `json:"keySource"`
	Env    string `json:"keyEnv,omitempty"`
	// InDaemon: sxh-daemon's environment holds Env; InShell: this
	// shell does; SameAsShell: both hold the same value (nil when not
	// compared).
	InDaemon    bool   `json:"keyEnvInDaemon"`
	InShell     bool   `json:"keyEnvInShell"`
	SameAsShell *bool  `json:"keyEnvSameAsShell,omitempty"`
	Stored      bool   `json:"stored"`
	StoredIn    string `json:"storedIn,omitempty"`
	Helper      bool   `json:"helper,omitempty"`
	Headers     bool   `json:"headers,omitempty"`
	KeyID       string `json:"keyId,omitempty"`
	// Origin is where the key goes (scheme, host, port; "" when the base
	// URL cannot be parsed); StoredOrigin where the stored key was stored
	// for; OriginMismatch: the stored key is not sent there. Unbound: the
	// stored key has no recorded origin and goes wherever the provider
	// points.
	Origin         string `json:"origin,omitempty"`
	StoredOrigin   string `json:"storedOrigin,omitempty"`
	OriginMismatch bool   `json:"storedOriginMismatch,omitempty"`
	Unbound        bool   `json:"storedUnbound,omitempty"`
	// Daemon: the row comes from the running daemon (else from this
	// shell's configuration and store).
	Daemon bool `json:"fromDaemon"`
}

// keyRows asks the daemon (runtime.keys, comparing this shell's values
// by salted hash) or, without one, reads the configuration and the
// store here.
func keyRows(ctx context.Context, c *client.Client, cfg *config.Config) ([]keyRow, *client.KeyStatus, error) {
	if c != nil {
		st, err := c.Keys(ctx, nil)
		if err == nil {
			st, err = c.Keys(ctx, client.CallerKeyEnv(st, os.LookupEnv))
		}
		if err == nil {
			match := map[string]*bool{}
			set := map[string]bool{}
			for _, v := range st.Variables {
				match[v.Name], set[v.Name] = v.Match, v.Set
			}
			var rows []keyRow
			for _, p := range st.Providers {
				r := keyRow{Name: p.Name, Type: p.Type, Default: p.Name == st.Default, Source: p.Source, Env: p.Env,
					InDaemon: p.EnvSet, Stored: p.Stored, StoredIn: p.StoredIn, Helper: p.Helper, Headers: p.Headers, KeyID: p.KeyID, Daemon: true,
					Origin: p.Origin, StoredOrigin: p.StoredOrigin, OriginMismatch: p.OriginMismatch, Unbound: p.Unbound}
				if p.Env != "" {
					v, ok := os.LookupEnv(p.Env)
					r.InShell = ok && v != ""
					if r.InShell && p.EnvSet {
						r.SameAsShell = match[p.Env]
					}
				}
				rows = append(rows, r)
			}
			return rows, &st, nil
		}
		var re *client.RPCError
		if !errors.As(err, &re) || re.Code != -32601 {
			return nil, nil, err
		}
		// An older daemon without runtime.keys: read here.
	}
	if cfg == nil {
		return nil, nil, errors.New("the daemon settings do not load")
	}
	store := keyStore()
	var rows []keyRow
	names := make([]string, 0, len(cfg.Providers.Registry))
	for n := range cfg.Providers.Registry {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		pc := cfg.Providers.Registry[n]
		if pc.Type != "openai" && pc.Type != "anthropic" {
			continue
		}
		r := keyRow{Name: n, Type: pc.Type, Default: n == cfg.Providers.Default, Env: pc.APIKeyEnv, Helper: pc.APIKeyHelper != "",
			Headers: pc.HasAuthHeader() || pc.CustomHeadersHelper != ""}
		envKey := pc.APIKeyFrom(nil)
		r.InShell = envKey != ""
		got, _ := store.Lookup(ctx, n)
		r.Stored, r.StoredIn, r.StoredOrigin = got.Key != "", got.Backend, got.Origin
		var parsed bool
		r.Origin, parsed = pc.KeyOrigin(nil)
		r.OriginMismatch = r.Stored && (!parsed || (got.Origin != "" && !config.SameOrigin(got.Origin, r.Origin)))
		r.Unbound = r.Stored && got.Origin == ""
		switch {
		case r.InShell:
			r.Source, r.KeyID = "env", store.KeyID(envKey)
		case r.Helper:
			r.Source = "helper"
		case r.Stored && !r.OriginMismatch:
			r.Source, r.KeyID = "stored", store.KeyID(got.Key)
		case r.Headers:
			r.Source = "headers"
		default:
			r.Source = "none"
		}
		rows = append(rows, r)
	}
	return rows, nil, nil
}

// keyFix is the command that gives a provider its key.
func keyFix(r keyRow) string {
	fix := "sxh auth set " + r.Name
	if r.Env != "" {
		// A session takes the key variables of the shell that starts it
		// (OWN-100): a new sxh from that shell needs no daemon restart.
		fix = "export " + r.Env + "=… and start sxh from that shell, or " + fix
	}
	return fix
}

// keyLine describes one row for people.
func keyLine(r keyRow) string {
	var b strings.Builder
	b.WriteString(r.Name + " (" + r.Type)
	if r.Default {
		b.WriteString(", default")
	}
	b.WriteString("): ")
	switch r.Source {
	case "headers":
		b.WriteString("credentials from request headers")
	case "env":
		b.WriteString("key from $" + r.Env)
		if r.Daemon {
			b.WriteString(" in sxh-daemon's environment")
			switch {
			case !r.InShell:
				b.WriteString(" (not set in this shell)")
			case r.SameAsShell != nil && *r.SameAsShell:
				b.WriteString(" (same value as this shell)")
			case r.SameAsShell != nil:
				b.WriteString(" (this shell has another value: sessions started from this shell use it)")
			}
		} else {
			b.WriteString(" (this shell; no daemon running)")
		}
	case "helper":
		b.WriteString("key from apiKeyHelper")
	case "stored":
		b.WriteString("stored key (" + storeLabel(r.StoredIn) + ")")
		if r.Daemon && r.InShell {
			b.WriteString("; this shell has $" + r.Env + ": sessions started from this shell use it instead")
		}
	default:
		b.WriteString("no key · fix: " + keyFix(r))
	}
	switch {
	case r.OriginMismatch && r.Origin == "":
		b.WriteString(" · the provider's base URL cannot be parsed: the stored key is not sent")
	case r.OriginMismatch:
		b.WriteString(" · the stored key was stored for " + r.StoredOrigin + " and the provider now sends to " + r.Origin + ": it is not sent (run `sxh auth set " + r.Name + "` again if that endpoint is right)")
	case r.Unbound:
		b.WriteString(" · the stored key is bound to no endpoint (stored before sxh recorded one): run `sxh auth set " + r.Name + "` again to bind it")
	}
	if r.KeyID != "" {
		b.WriteString(" · key " + r.KeyID)
	}
	if r.Stored && r.Source != "stored" && !r.OriginMismatch {
		b.WriteString(" · a stored key is kept too")
	}
	return b.String()
}

func authStatusText(w io.Writer, rows []keyRow) {
	if len(rows) == 0 {
		fmt.Fprintln(w, "No provider is configured. Run `sxh config init` to write a starter ~/.sxh/settings.json (or add one under \"providers\" there), or run `sxh auth set anthropic` (or openai).")
	}
	for _, r := range rows {
		fmt.Fprintln(w, keyLine(r))
	}
}

// authStatus is `sxh auth status`: each provider, where its key comes
// from and whether it is present, never a value. The JSON keeps Claude
// Code's keys (loggedIn, authMethod, configDirectory,
// projectsDirectory). The status is 1 when no provider has a key, as
// Claude Code's when nothing is signed in.
func authStatus(ctx context.Context, w io.Writer, c *client.Client, cfg *config.Config, text bool) error {
	rows, _, err := keyRows(ctx, c, cfg)
	if err != nil {
		return err
	}
	logged, method := false, "none"
	for _, r := range rows {
		if r.Source == "none" {
			continue
		}
		logged = true
		if r.Default || method == "none" {
			method = map[string]string{"env": "api_key", "helper": "api_key_helper", "headers": "headers", "stored": "stored_api_key"}[r.Source]
		}
	}
	if text {
		authStatusText(w, rows)
	} else {
		if rows == nil {
			rows = []keyRow{}
		}
		out := map[string]any{
			"loggedIn": logged, "authMethod": method, "providers": rows, "store": keyStore().Name(),
			"configDirectory": sxhhome.Dir(), "projectsDirectory": filepath.Join(sxhhome.Dir(), "projects"),
		}
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Fprintln(w, string(b))
	}
	if !logged {
		return exitCode(1)
	}
	return nil
}

// authStatusRun runs `sxh auth status` with or without a daemon.
func authStatusRun(p *cmdline.Parsed) int {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cfg, _ := config.LoadRuntime("", nil)
	var c *client.Client
	if cl, err := connect(ctx); err == nil {
		c = cl
		defer c.Close()
	}
	return report(os.Stderr, authStatus(ctx, os.Stdout, c, cfg, p.Has("text")))
}

// daemonEnv is `sxh daemon env`: the credential variables of the
// daemon's configuration, whether its environment holds each and where
// it came from (its launch, or a restart that carried it), never a
// value.
func daemonEnv(ctx context.Context, w io.Writer, c *client.Client, asJSON bool) error {
	st, err := c.Keys(ctx, nil)
	if err == nil {
		st, err = c.Keys(ctx, client.CallerKeyEnv(st, os.LookupEnv))
	}
	if err != nil {
		var re *client.RPCError
		if errors.As(err, &re) && re.Code == -32601 {
			return plain("this sxh-daemon predates runtime.keys: run `sxh daemon restart` to update it")
		}
		return err
	}
	if asJSON {
		b, _ := json.MarshalIndent(st.Variables, "", "  ")
		fmt.Fprintln(w, string(b))
		return nil
	}
	if len(st.Variables) == 0 {
		fmt.Fprintln(w, "The configuration names no credential variable.")
		return nil
	}
	width := 0
	for _, v := range st.Variables {
		width = max(width, len(v.Name))
	}
	for _, v := range st.Variables {
		state := "not set"
		if v.Set {
			state = "set (" + map[string]string{"launch": "since the daemon started", "restart": "carried by a restart"}[v.Source] + ")"
		}
		used := v.Role
		if len(v.Providers) > 0 {
			used += " of " + strings.Join(v.Providers, ", ")
		}
		line := fmt.Sprintf("%-*s  %s · %s", width, v.Name, state, used)
		if v.Match != nil {
			if *v.Match {
				line += " · same as this shell"
			} else if v.Set {
				line += " · this shell has another value"
			} else {
				line += " · this shell has it"
			}
		}
		fmt.Fprintln(w, line)
	}
	return nil
}
