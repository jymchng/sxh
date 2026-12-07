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
	"github.com/sxh-io/sxh/internal/runtimedir"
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

// autoModeCall asks sxh-daemon (replaced in tests): the rules, the
// user's settings and the model are the daemon's, and the client reaches
// them over the protocol only (ARCH-01).
var autoModeCall = func(ctx context.Context, method string, params, out any) error {
	cfg, err := config.LoadRuntime("", nil)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	runtimedir.ForClient(cfg)
	c, err := client.DialUnix(ctx, cfg.Socket.Path, client.Options{Token: os.Getenv("SXH_AUTH_TOKEN")})
	if err != nil {
		return fmt.Errorf("connect: %w (is the daemon running? `sxh daemon start`)", err)
	}
	defer c.Close()
	return c.Do(ctx, method, params, out)
}

// autoModeRules is the result of permission.auto_mode.rules.
type autoModeRules struct {
	Defaults autoModeRulesJSON `json:"defaults"`
	Config   autoModeRulesJSON `json:"config"`
	Custom   bool              `json:"custom"`
}

// autoModeResetView is the result of permission.auto_mode.reset.
type autoModeResetView struct {
	File    string `json:"file"`
	Present bool   `json:"present"`
	Members []struct {
		Name    string `json:"name"`
		Entries int    `json:"entries"`
	} `json:"members"`
	Removed bool `json:"removed"`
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
		var rules autoModeRules
		if err := autoModeCall(ctx, "permission.auto_mode.rules", map[string]any{}, &rules); err != nil {
			fmt.Fprintln(stderr, "sxh: auto-mode:", err)
			return 1
		}
		d := rules.Defaults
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
			d = autoModeRulesJSON{Allow: keep(d.Allow), SoftDeny: keep(d.SoftDeny), HardDeny: keep(d.HardDeny), Environment: keep(d.Environment)}
		}
		return rulesOut(stdout, d)
	case "config":
		if fs.Parse(args) != nil {
			return 2
		}
		var rules autoModeRules
		if err := autoModeCall(ctx, "permission.auto_mode.rules", map[string]any{}, &rules); err != nil {
			fmt.Fprintln(stderr, "sxh: auto-mode:", err)
			return 1
		}
		return rulesOut(stdout, rules.Config)
	case "critique":
		model := fs.String("model", "", "model to use")
		if fs.Parse(args) != nil {
			return 2
		}
		var rules autoModeRules
		if err := autoModeCall(ctx, "permission.auto_mode.rules", map[string]any{}, &rules); err == nil && !rules.Custom {
			fmt.Fprint(stdout, autoModeNoCustom)
			return 0
		}
		fmt.Fprint(stdout, "Analyzing your auto mode rules…\n\n")
		var out struct {
			Custom bool   `json:"custom"`
			Text   string `json:"text"`
		}
		err := autoModeCall(ctx, "permission.auto_mode.critique", map[string]any{"model": *model}, &out)
		switch {
		case err != nil:
			fmt.Fprintf(stdout, "\nCouldn't analyze rules: %v\n", err)
		case !out.Custom:
			fmt.Fprint(stdout, autoModeNoCustom)
		default:
			fmt.Fprintln(stdout, strings.TrimSpace(out.Text))
		}
		return 0
	case "reset":
		yes := false
		fs.BoolVar(&yes, "y", false, "skip the confirmation prompt")
		fs.BoolVar(&yes, "yes", false, "skip the confirmation prompt")
		if fs.Parse(args) != nil {
			return 2
		}
		return autoModeReset(ctx, yes, stdin, stdout, stderr)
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

// autoModeReset removes the autoMode member of the user settings file
// (sxh-daemon reads and writes the file).
func autoModeReset(ctx context.Context, yes bool, stdin io.Reader, stdout, stderr io.Writer) int {
	var view autoModeResetView
	if err := autoModeCall(ctx, "permission.auto_mode.reset", map[string]any{"apply": false}, &view); err != nil {
		fmt.Fprintln(stderr, "sxh: auto-mode:", err)
		return 1
	}
	if !view.Present {
		fmt.Fprintf(stdout, "Auto mode configuration is already at defaults — %s has no autoMode section.\n", view.File)
		return 0
	}
	fmt.Fprintf(stdout, "This resets auto mode to its defaults by removing the autoMode section from %s:\n", view.File)
	for _, m := range view.Members {
		switch {
		case m.Entries < 0:
			fmt.Fprintf(stdout, "  - %s\n", m.Name)
		case m.Entries == 1:
			fmt.Fprintf(stdout, "  - %s (1 entry)\n", m.Name)
		default:
			fmt.Fprintf(stdout, "  - %s (%d entries)\n", m.Name, m.Entries)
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
	if err := autoModeCall(ctx, "permission.auto_mode.reset", map[string]any{"apply": true}, &view); err != nil {
		fmt.Fprintln(stderr, "sxh: auto-mode:", err)
		return 1
	}
	fmt.Fprintf(stdout, "Auto mode configuration reset to defaults — autoMode section removed from %s.\n", view.File)
	fmt.Fprintln(stdout, "Run `sxh auto-mode config` to see the effective rules.")
	return 0
}
