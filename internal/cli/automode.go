package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/sxh-io/sxh/internal/cli/cmdline"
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

// autoModeTree is the `auto-mode` command with Claude Code's
// subcommands, options and help (commander's parsing and errors).
func autoModeTree(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer) *cmdline.Command {
	rules := func() (autoModeRules, error) {
		var r autoModeRules
		err := autoModeCall(ctx, "permission.auto_mode.rules", map[string]any{}, &r)
		return r, err
	}
	return &cmdline.Command{
		Name: "auto-mode", Summary: "Inspect or reset auto mode configuration", HelpCommand: true,
		Commands: []*cmdline.Command{
			{
				Name: "config", AnyArgs: true, Summary: "Print the auto mode config in use as JSON: your settings where set, defaults otherwise",
				Run: func(*cmdline.Parsed) int {
					r, err := rules()
					if err != nil {
						fmt.Fprintln(stderr, "sxh: auto-mode:", err)
						return 1
					}
					return rulesOut(stdout, r.Config)
				},
			},
			{
				Name: "critique", AnyArgs: true, Summary: "Get AI feedback on your custom auto mode rules",
				Options: []*cmdline.Option{opt("--model <model>", "Model to use")},
				Run: func(p *cmdline.Parsed) int {
					if r, err := rules(); err == nil && !r.Custom {
						fmt.Fprint(stdout, autoModeNoCustom)
						return 0
					}
					fmt.Fprint(stdout, "Analyzing your auto mode rules…\n\n")
					var out struct {
						Custom bool   `json:"custom"`
						Text   string `json:"text"`
					}
					err := autoModeCall(ctx, "permission.auto_mode.critique", map[string]any{"model": p.String("model")}, &out)
					switch {
					case err != nil:
						fmt.Fprintf(stdout, "\nCouldn't analyze rules: %v\n", err)
					case !out.Custom:
						fmt.Fprint(stdout, autoModeNoCustom)
					default:
						fmt.Fprintln(stdout, strings.TrimSpace(out.Text))
					}
					return 0
				},
			},
			{
				Name: "defaults", AnyArgs: true, Summary: "Print the default auto mode environment, allow, soft_deny, and hard_deny rules as JSON",
				Options: []*cmdline.Option{opt("--label <prefix>", "Show only rules whose label starts with this prefix (case-insensitive)")},
				Run: func(p *cmdline.Parsed) int {
					r, err := rules()
					if err != nil {
						fmt.Fprintln(stderr, "sxh: auto-mode:", err)
						return 1
					}
					d := r.Defaults
					if label := strings.ToLower(p.String("label")); label != "" {
						keep := func(in []string) []string {
							out := []string{}
							for _, r := range in {
								if strings.HasPrefix(strings.ToLower(strings.TrimLeft(r, "*")), label) {
									out = append(out, r)
								}
							}
							return out
						}
						d = autoModeRulesJSON{Allow: keep(d.Allow), SoftDeny: keep(d.SoftDeny), HardDeny: keep(d.HardDeny), Environment: keep(d.Environment)}
					}
					return rulesOut(stdout, d)
				},
			},
			{
				Name: "reset", AnyArgs: true, Summary: "Reset auto mode to its defaults by removing the autoMode section from your user settings file",
				Options: []*cmdline.Option{opt("-y, --yes", "Skip the confirmation prompt")},
				Run: func(p *cmdline.Parsed) int {
					return autoModeReset(ctx, p.Has("yes"), stdin, stdout, stderr)
				},
			},
		},
	}
}

// autoModeCmd runs `sxh auto-mode …` and returns the exit status:
// commander's errors (status 1) and help pages (stdout, status 0).
func autoModeCmd(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return runTree(autoModeTree(ctx, stdin, stdout, stderr), args, stdout, stderr)
}

// runTree parses args as the arguments of cmd, a command of sxh, and
// runs the subcommand they select. As commander: a help page asked for
// goes to stdout (status 0); the command alone prints its help on
// stderr, and an error its message, both with status 1.
func runTree(cmd *cmdline.Command, args []string, stdout, stderr io.Writer) int {
	root := &cmdline.Command{Name: "sxh", Commands: []*cmdline.Command{cmd}}
	p, err := root.Parse(append([]string{cmd.Name}, args...))
	if err != nil {
		fmt.Fprintln(stderr, err.Error())
		return 1
	}
	if p.Help {
		fmt.Fprint(stdout, p.Command.Help(0))
		return 0
	}
	if p.Command.Run == nil {
		fmt.Fprint(stderr, p.Command.Help(0))
		return 1
	}
	return p.Command.Run(p)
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
