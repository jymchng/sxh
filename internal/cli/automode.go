package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/permissions/automode"
	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/pkg/client"
)

// `sxh auto-mode` inspects or resets the auto mode configuration, as
// `claude auto-mode` does in Claude Code 2.1.337 (PERM-31):
//
//	defaults [--label PREFIX]  the built-in rules as JSON
//	config                     the rules in use as JSON
//	critique [--model MODEL]   a model's feedback on the custom rules
//	reset [-y]                 remove autoMode from the user settings

const autoModeUsage = `Usage: sxh auto-mode [options] [command]

Inspect or reset auto mode configuration

Options:
  -h, --help          Display help for command

Commands:
  config              Print the auto mode config in use as JSON: your settings
                      where set, defaults otherwise
  critique [options]  Get AI feedback on your custom auto mode rules
  defaults [options]  Print the default auto mode environment, allow, soft_deny,
                      and hard_deny rules as JSON
  help [command]      display help for command
  reset [options]     Reset auto mode to its defaults by removing the autoMode
                      section from your user settings file
`

func init() { Commands = append(Commands, "auto-mode") }

// autoModeRulesJSON is the JSON both `defaults` and `config` print, in
// Claude Code's member order.
type autoModeRulesJSON struct {
	Allow       []string `json:"allow"`
	SoftDeny    []string `json:"soft_deny"`
	HardDeny    []string `json:"hard_deny"`
	Environment []string `json:"environment"`
}

func rulesJSON(r automode.Rules) autoModeRulesJSON {
	list := func(l []string) []string {
		if l == nil {
			return []string{}
		}
		return l
	}
	return autoModeRulesJSON{Allow: list(r.Allow), SoftDeny: list(r.SoftDeny), HardDeny: list(r.HardDeny), Environment: list(r.Environment)}
}

// autoModeCritiquer asks the daemon for the critique (replaced in tests).
var autoModeCritiquer = func(ctx context.Context, model string) (custom bool, text string, err error) {
	cfg, err := config.LoadRuntime("", nil)
	if err != nil {
		return false, "", fmt.Errorf("config: %w", err)
	}
	runtimedir.ForClient(cfg)
	c, err := client.DialUnix(ctx, cfg.Socket.Path, client.Options{Token: os.Getenv("SXH_AUTH_TOKEN")})
	if err != nil {
		return false, "", fmt.Errorf("connect: %w (is the daemon running? `sxh daemon start`)", err)
	}
	defer c.Close()
	var out struct {
		Custom bool   `json:"custom"`
		Text   string `json:"text"`
	}
	if err := c.Do(ctx, "permission.auto_mode.critique", map[string]any{"model": model}, &out); err != nil {
		return false, "", err
	}
	return out.Custom, out.Text, nil
}

// autoModeCmd runs `sxh auto-mode …` and returns the exit status.
func autoModeCmd(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "" || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(stdout, autoModeUsage)
		return 0
	}
	verb, args := args[0], args[1:]
	fs := flag.NewFlagSet("auto-mode "+verb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	switch verb {
	case "defaults":
		label := fs.String("label", "", "show only rules whose label starts with this prefix (case-insensitive)")
		if fs.Parse(args) != nil {
			return 2
		}
		d := automode.Defaults()
		if *label != "" {
			keep := func(in []string) []string {
				out := []string{}
				for _, r := range in {
					if strings.HasPrefix(strings.ToLower(strings.TrimLeft(r, "*")), strings.ToLower(*label)) {
						out = append(out, r)
					}
				}
				return out
			}
			d = automode.Rules{Allow: keep(d.Allow), SoftDeny: keep(d.SoftDeny), HardDeny: keep(d.HardDeny), Environment: keep(d.Environment)}
		}
		return rulesOut(stdout, rulesJSON(d))
	case "config":
		if fs.Parse(args) != nil {
			return 2
		}
		r, err := autoModeRulesInUse()
		if err != nil {
			fmt.Fprintln(stderr, "sxh: auto-mode:", err)
			return 1
		}
		return rulesOut(stdout, rulesJSON(r.Resolve()))
	case "critique":
		model := fs.String("model", "", "model to use")
		if fs.Parse(args) != nil {
			return 2
		}
		if r, err := autoModeRulesInUse(); err == nil && !r.Custom() {
			fmt.Fprint(stdout, autoModeNoCustom)
			return 0
		}
		fmt.Fprint(stdout, "Analyzing your auto mode rules…\n\n")
		custom, text, err := autoModeCritiquer(ctx, *model)
		switch {
		case err != nil:
			fmt.Fprintf(stdout, "\nCouldn't analyze rules: %v\n", err)
		case !custom:
			fmt.Fprint(stdout, autoModeNoCustom)
		default:
			fmt.Fprintln(stdout, strings.TrimSpace(text))
		}
		return 0
	case "reset":
		yes := false
		fs.BoolVar(&yes, "y", false, "skip the confirmation prompt")
		fs.BoolVar(&yes, "yes", false, "skip the confirmation prompt")
		if fs.Parse(args) != nil {
			return 2
		}
		return autoModeReset(yes, stdin, stdout, stderr)
	}
	fmt.Fprintf(stderr, "error: unknown command '%s'\n", verb)
	return 1
}

const autoModeNoCustom = "No custom auto mode rules found.\n\n" +
	"Add rules to your settings file under autoMode.{allow, soft_deny, hard_deny, environment}.\n" +
	"Run `sxh auto-mode defaults` to see the default rules for reference.\n"

func rulesOut(w io.Writer, v any) int {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return 1
	}
	return 0
}

// autoModeRulesInUse joins, list by list, the daemon configuration's
// auto_mode entries and the autoMode settings of the user and managed
// scopes, as sxh-daemon does for a session (the project and local scopes
// may not set these lists).
func autoModeRulesInUse() (automode.Rules, error) {
	var r automode.Rules
	if cfg, err := config.LoadRuntime("", nil); err == nil {
		c := cfg.AutoMode
		r = automode.Rules{Allow: c.Allow, SoftDeny: c.SoftDeny, HardDeny: c.HardDeny, Environment: c.Environment}
	} else {
		return r, fmt.Errorf("config: %w", err)
	}
	home, _ := os.UserHomeDir()
	snap := settings.NewStore(settings.ResolvePaths(), nil, home).Snapshot("", false)
	for key, dst := range map[string]*[]string{
		settings.KeyAutoAllow: &r.Allow, settings.KeyAutoSoftDeny: &r.SoftDeny,
		settings.KeyAutoHardDeny: &r.HardDeny, settings.KeyAutoEnvironment: &r.Environment,
	} {
		if list, set := snap.StringsFrom(key, settings.AutoModeScopes); set {
			if *dst == nil {
				*dst = []string{}
			}
			*dst = append(*dst, list...)
		}
	}
	return r, nil
}

// autoModeReset removes the autoMode member of the user settings file.
func autoModeReset(yes bool, stdin io.Reader, stdout, stderr io.Writer) int {
	path := settings.ResolvePaths().User
	if path == "" {
		fmt.Fprintln(stderr, "sxh: auto-mode: no user settings file on this machine")
		return 1
	}
	raw, ok, err := settings.Member(path, "autoMode")
	if err != nil {
		fmt.Fprintln(stderr, "sxh: auto-mode:", err)
		return 1
	}
	if !ok {
		fmt.Fprintf(stdout, "Auto mode configuration is already at defaults — %s has no autoMode section.\n", path)
		return 0
	}
	fmt.Fprintf(stdout, "This resets auto mode to its defaults by removing the autoMode section from %s:\n", path)
	// The members in the file's order.
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	if tok, err := dec.Token(); err == nil && tok == json.Delim('{') {
		for dec.More() {
			name, _ := dec.Token()
			var v json.RawMessage
			if dec.Decode(&v) != nil {
				break
			}
			var list []json.RawMessage
			if json.Unmarshal(v, &list) == nil {
				noun := "entries"
				if len(list) == 1 {
					noun = "entry"
				}
				fmt.Fprintf(stdout, "  - %v (%d %s)\n", name, len(list), noun)
			} else {
				fmt.Fprintf(stdout, "  - %v\n", name)
			}
		}
	}
	if !yes {
		fmt.Fprint(stdout, "Reset auto mode configuration to defaults? [y/N] ")
		line, _ := bufio.NewReader(stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			fmt.Fprintln(stdout, "Aborted.")
			return 0
		}
	}
	if _, err := settings.RemoveMember(path, "autoMode"); err != nil {
		fmt.Fprintln(stderr, "sxh: auto-mode:", err)
		return 1
	}
	fmt.Fprintf(stdout, "Auto mode configuration reset to defaults — autoMode section removed from %s.\n", path)
	fmt.Fprintln(stdout, "Run `sxh auto-mode config` to see the effective rules.")
	return 0
}
