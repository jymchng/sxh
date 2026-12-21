package configcli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/sxh-io/sxh/internal/cli/cmdline"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/settings/example"
)

// schemaURL is the "$schema" of a starter file: editor support only.
const schemaURL = "https://json.schemastore.org/claude-code-settings.json"

// secretDenyRules keep a session from reading the usual secrets. They
// only deny: nothing is allowed that was not allowed before.
var secretDenyRules = []string{"Read(./.env)", "Read(./.env.*)", "Read(~/.ssh/**)"}

// envNamePattern is the name of an environment variable.
var envNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// member is one member of a JSON object; members keeps their order.
type member struct {
	name  string
	value any
}

type members []member

func (m members) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, kv := range m {
		if i > 0 {
			b.WriteByte(',')
		}
		name, _ := json.Marshal(kv.name)
		b.Write(name)
		b.WriteByte(':')
		var vb bytes.Buffer
		enc := json.NewEncoder(&vb)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(kv.value); err != nil {
			return nil, err
		}
		b.Write(bytes.TrimSpace(vb.Bytes()))
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// provider is the provider entry of a starter file.
type provider struct {
	name, typ, url, keyEnv, model string
	discover                      bool
	// found says where the provider comes from, for the report.
	found string
}

func (pr *provider) entry() members {
	m := members{{"type", pr.typ}}
	if pr.url != "" {
		m = append(m, member{"baseUrl", pr.url})
	}
	if pr.keyEnv != "" {
		m = append(m, member{"apiKeyEnv", pr.keyEnv})
	}
	if pr.model != "" {
		m = append(m, member{"model", pr.model})
	}
	if pr.discover {
		m = append(m, member{"discoverModels", true})
	}
	return m
}

// starterProvider settles the provider of a starter file: the one the
// options describe, else the one the environment shows (the variables
// sxh-daemon detects a provider from), else none. The key itself is
// never read into the file: the entry names its variable.
func (r *run) starterProvider(p *cmdline.Parsed) (*provider, error) {
	pr := &provider{name: p.String("provider"), typ: p.String("provider-type"), url: p.String("provider-url"), keyEnv: p.String("api-key-env"), model: p.String("model")}
	described := p.Has("provider") || p.Has("provider-type") || p.Has("provider-url") || p.Has("api-key-env")
	switch {
	case described:
		pr.found = "from the options"
		if pr.typ == "" {
			switch {
			case pr.url != "" || pr.keyEnv == config.EnvOpenAIKey:
				// A base URL names an OpenAI-compatible endpoint.
				pr.typ = "openai"
			case pr.keyEnv == config.EnvAnthropicKey:
				pr.typ = "anthropic"
			default:
				return nil, failf("which API does the provider speak? Give --provider-type anthropic or --provider-type openai (an OpenAI-compatible endpoint)")
			}
		}
		if pr.keyEnv == "" {
			pr.keyEnv = map[string]string{"anthropic": config.EnvAnthropicKey, "openai": config.EnvOpenAIKey}[pr.typ]
		}
	case r.Getenv(config.EnvAnthropicKey) != "":
		pr.typ, pr.keyEnv, pr.url = "anthropic", config.EnvAnthropicKey, r.Getenv("ANTHROPIC_BASE_URL")
		pr.found = "$" + config.EnvAnthropicKey + " is set"
	case r.Getenv(config.EnvOpenAIKey) != "":
		pr.typ, pr.keyEnv, pr.url = "openai", config.EnvOpenAIKey, r.Getenv("OPENAI_BASE_URL")
		pr.found = "$" + config.EnvOpenAIKey + " is set"
	default:
		return nil, nil
	}
	if pr.name == "" {
		pr.name = pr.typ
	}
	if pr.url != "" {
		if u, err := url.Parse(pr.url); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, failf("the provider's base URL %q is not an http(s) URL (for example http://localhost:4000/v1)", pr.url)
		}
	}
	if !envNamePattern.MatchString(pr.keyEnv) {
		return nil, failf("--api-key-env takes the name of an environment variable (for example %s), not the key itself", config.EnvOpenAIKey)
	}
	// A provider entry names a model, or takes its models from the
	// endpoint: the loader refuses one with neither.
	if pr.model == "" {
		switch {
		case pr.url != "":
			pr.discover = true
		case pr.typ == "anthropic":
			pr.model = config.DefaultAnthropicModel
		default:
			pr.model = config.DefaultOpenAIModel
		}
	}
	return pr, nil
}

// starter builds the content of a starter file of a scope.
func starter(scope settings.Scope, minimal bool, pr *provider, model string) ([]byte, error) {
	doc := members{{"$schema", schemaURL}}
	switch {
	case model != "" && pr != nil:
		doc = append(doc, member{"model", pr.name + "/" + model})
	case model != "":
		doc = append(doc, member{"model", model})
	}
	if pr != nil {
		doc = append(doc, member{"providers", members{{pr.name, pr.entry()}}})
	}
	if !minimal {
		none := []string{}
		switch scope {
		case settings.ScopeLocal:
			// Personal overrides of one project.
			doc = append(doc,
				member{"permissions", members{{"allow", none}}},
				member{"env", members{}})
		case settings.ScopeProject:
			// What a team shares: rules, environment, hooks.
			doc = append(doc,
				member{"permissions", members{{"allow", none}, {"ask", none}, {"deny", secretDenyRules}}},
				member{"env", members{}},
				member{"hooks", members{}})
		default:
			doc = append(doc,
				member{"permissions", members{{"allow", none}, {"ask", none}, {"deny", secretDenyRules}, {"additionalDirectories", none}}},
				member{"env", members{}},
				member{"hooks", members{}})
		}
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, raw, "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

// checkContent validates a settings file's content with the loader and
// returns its problems as doctor's lines (nil when it has none).
func (r *run) checkContent(scope settings.Scope, path, ws string, data []byte) (lines []string, fatal bool) {
	f := settings.Parse(scope, path, data)
	var errs []settings.ValidationError
	for _, d := range f.Diagnostics {
		sev := "fatal"
		if d.Kind != settings.KindValidation || d.Severity == settings.SeverityWarning {
			sev = "warning"
		} else {
			fatal = true
		}
		errs = append(errs, settings.ValidationError{File: r.show(d.File, ws), Path: d.Key, Message: d.Message, Severity: sev, Suggestion: d.Suggestion})
	}
	return settings.DoctorLines(errs), fatal
}

// backup moves a file aside as <file>.bak, or <file>.bak.N when that
// name is taken, and returns the name.
func backup(path string) (string, error) {
	name := path + ".bak"
	for n := 1; ; n++ {
		if _, err := os.Lstat(name); errors.Is(err, os.ErrNotExist) {
			break
		}
		name = fmt.Sprintf("%s.bak.%d", path, n)
		if n > 10000 {
			return "", fmt.Errorf("too many backups of %s", path)
		}
	}
	return name, os.Rename(path, name)
}

func (r *run) cmdInit(p *cmdline.Parsed) error {
	t, err := r.target(p, settings.ScopeUser)
	if err != nil {
		return err
	}
	if err := r.writable(t); err != nil {
		return err
	}
	shown := r.show(t.path, t.workspace)
	var pr *provider
	if t.scope == settings.ScopeUser {
		if pr, err = r.starterProvider(p); err != nil {
			return err
		}
	} else if p.Has("provider") || p.Has("provider-type") || p.Has("provider-url") || p.Has("api-key-env") {
		return failf("providers belong to the user settings: sxh-daemon serves every project and does not read them from %s. Run `sxh config init` (user scope) with the provider options.", shown)
	}
	content, err := starter(t.scope, p.Has("minimal"), pr, p.String("model"))
	if err != nil {
		return err
	}
	if lines, _ := r.checkContent(t.scope, t.path, t.workspace, content); len(lines) > 0 {
		return failf("the starter file would not be valid, so nothing was written:\n%s", strings.Join(lines, "\n"))
	}

	w := r.Stdout
	_, statErr := os.Lstat(t.path)
	exists := statErr == nil
	wrote := false
	switch {
	case exists && !p.Has("force"):
		fmt.Fprintf(w, "%s exists: left as it is. (--force replaces it and keeps the old file as %s.bak.)\n", shown, filepath.Base(t.path))
	default:
		if exists {
			bak, err := backup(t.path)
			if err != nil {
				return failf("cannot keep a copy of %s: %v", shown, errText(err))
			}
			fmt.Fprintf(w, "Kept the old file as %s\n", r.show(bak, t.workspace))
		}
		if err := settings.WriteFile(t.path, t.workspace, content, t.scope); err != nil {
			return err
		}
		wrote = true
		fmt.Fprintf(w, "Wrote %s\n", r.where(t))
		if t.scope == settings.ScopeLocal {
			if settings.EnsureGitIgnored(t.workspace, t.path) == settings.GitIgnoreAdded {
				fmt.Fprintf(w, "git now ignores %s (added to .git/info/exclude)\n", shown)
			}
		}
		if pr != nil {
			line := fmt.Sprintf("  provider %q (%s, %s): the key is read from $%s", pr.name, pr.typ, pr.found, pr.keyEnv)
			if pr.url != "" {
				line += ", endpoint " + pr.url
			}
			if pr.model != "" {
				line += ", model " + pr.model
			} else {
				line += ", models from the endpoint"
			}
			fmt.Fprintln(w, line)
		}
	}
	// The annotated reference, beside the user file. A project gets
	// none: the example describes a user file, and a project directory
	// is checked in.
	if t.scope == settings.ScopeUser {
		ex := filepath.Join(filepath.Dir(t.path), example.FileName)
		if err := os.MkdirAll(filepath.Dir(ex), 0o755); err != nil {
			return failf("%v", err)
		}
		if err := os.WriteFile(ex, example.JSONC, 0o644); err != nil {
			return failf("cannot write %s: %v", r.show(ex, ""), errText(err))
		}
		fmt.Fprintf(w, "Wrote %s: every key with a comment. A reference: sxh never reads it.\n", r.show(ex, ""))
	}

	if wrote && t.scope == settings.ScopeUser && pr == nil {
		fmt.Fprintln(w)
		fmt.Fprintf(w, "No model provider: neither $%s nor $%s is set, so the file has no \"providers\" block.\n", config.EnvAnthropicKey, config.EnvOpenAIKey)
		fmt.Fprintln(w, "Add one of these ways:")
		fmt.Fprintln(w, "  sxh auth set anthropic                 store a key (or: sxh auth set openai)")
		fmt.Fprintf(w, "  export %s=…             then: sxh daemon restart\n", config.EnvAnthropicKey)
		fmt.Fprintln(w, "  sxh config set providers.<name> '{\"type\":\"openai\",\"baseUrl\":\"<url>\",\"apiKeyEnv\":\"<NAME>\",\"model\":\"<model>\"}'")
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Next:")
	switch t.scope {
	case settings.ScopeUser:
		fmt.Fprintln(w, "  sxh config set model <model>                          the default model")
		fmt.Fprintln(w, "  sxh config add permissions.allow 'Bash(git status)'   allow a command without asking")
	case settings.ScopeProject:
		fmt.Fprintln(w, "  sxh config add permissions.allow 'Bash(npm test:*)' --project   a rule for everyone on the project")
		fmt.Fprintln(w, "  git add "+filepath.ToSlash(filepath.Join(settings.ProjectDir, settings.ProjectFile))+"                              share it")
	case settings.ScopeLocal:
		fmt.Fprintln(w, "  sxh config set model <model> --local                  your model for this project")
	}
	flag := ""
	if t.scope != settings.ScopeUser {
		flag = " --" + string(t.scope)
	}
	fmt.Fprintf(w, "  sxh config edit%-39sopen the file in $EDITOR\n", flag)
	fmt.Fprintln(w, "  sxh config keys [pattern]                             the keys there are; sxh config describe <key>")
	fmt.Fprintln(w, "  sxh config validate                                   check the files; sxh doctor checks the installation")
	if wrote && pr != nil {
		if p.Has("restart") {
			return r.restartNote(p, settings.KeyProviders, true)
		}
		if r.DaemonRunning != nil && r.DaemonRunning() {
			fmt.Fprintln(w, "  sxh daemon restart                                    apply providers now (sxh-daemon also restarts itself once no turn runs)")
		}
	}
	return nil
}

// ---- edit ----

// editor is the user's editor: $VISUAL, $EDITOR, then vi.
func (r *run) editor() string {
	for _, k := range []string{"VISUAL", "EDITOR"} {
		if v := strings.TrimSpace(r.Getenv(k)); v != "" {
			return v
		}
	}
	return "vi"
}

// daemonKeys are the top-level keys sxh-daemon reads when it starts.
var daemonKeys = []string{settings.KeyProviders, settings.KeyDaemon, settings.KeyAPIKeyHelper, settings.KeyCustomHeadersHelper, "proxyAuthHelper"}

// topLevel is the raw top-level members of a settings file's content
// (nil when it is not a JSON object).
func topLevel(data []byte) map[string]json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal(data, &m) != nil {
		return nil
	}
	return m
}

func sameJSON(a, b json.RawMessage) bool {
	var ca, cb bytes.Buffer
	if json.Compact(&ca, a) != nil || json.Compact(&cb, b) != nil {
		return bytes.Equal(a, b)
	}
	return bytes.Equal(ca.Bytes(), cb.Bytes())
}

func (r *run) cmdEdit(p *cmdline.Parsed) error {
	t, err := r.target(p, settings.ScopeUser)
	if err != nil {
		return err
	}
	if err := r.writable(t); err != nil {
		return err
	}
	shown := r.show(t.path, t.workspace)
	before, err := os.ReadFile(t.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		// A new file starts from what init writes.
		var pr *provider
		if t.scope == settings.ScopeUser {
			pr, _ = r.starterProvider(p)
		}
		content, err := starter(t.scope, false, pr, "")
		if err != nil {
			return err
		}
		if err := settings.WriteFile(t.path, t.workspace, content, t.scope); err != nil {
			return err
		}
		fmt.Fprintf(r.Stdout, "Created %s from the starter content (sxh config init).\n", shown)
		if t.scope == settings.ScopeLocal {
			settings.EnsureGitIgnored(t.workspace, t.path)
		}
		before = nil
	case err != nil:
		return failf("%s: %v", shown, errText(err))
	}
	if r.Edit == nil {
		return failf("no editor can be started here")
	}
	in := bufio.NewReader(r.Stdin)
	for {
		if err := r.Edit(r.editor(), t.path); err != nil {
			return failf("the editor (%s) failed: %v (set $VISUAL or $EDITOR)", r.editor(), err)
		}
		after, err := os.ReadFile(t.path)
		if err != nil {
			return failf("%s: %v", shown, errText(err))
		}
		lines, _ := r.checkContent(t.scope, t.path, t.workspace, after)
		if len(lines) == 0 {
			if before != nil && bytes.Equal(before, after) {
				fmt.Fprintf(r.Stdout, "No changes to %s.\n", r.where(t))
				return nil
			}
			fmt.Fprintf(r.Stdout, "%s is valid.\n", r.where(t))
			was, now := topLevel(before), topLevel(after)
			for _, k := range daemonKeys {
				if _, had := was[k]; had != (now[k] != nil) || !sameJSON(was[k], now[k]) {
					return r.restartNote(p, k, true)
				}
			}
			return nil
		}
		fmt.Fprintf(r.Stderr, "%s has problems:\n%s\n", r.where(t), strings.Join(lines, "\n"))
		if !r.Interactive {
			fmt.Fprintln(r.Stderr, settings.DialogFooter+" Fix it with `sxh config edit`.")
			return errSilent
		}
		fmt.Fprint(r.Stderr, "Fix it now? [Y/n] ")
		answer, readErr := in.ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(answer)); a == "n" || a == "no" || (readErr == io.EOF && a == "") {
			fmt.Fprintln(r.Stderr, "Left as it is. "+settings.DialogFooter)
			return errSilent
		}
	}
}
