package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"

	"github.com/sxh-io/sxh/internal/cli/cmdline"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// `sxh config` reads and changes the settings files from the shell
// (plan.md D22, CFG-18..23):
//
//	path [--all]             where the files are
//	init                     a starter settings.json and the annotated example
//	get|list                 the settings in effect, or one file's
//	set|unset|add|remove     change one key
//	keys|describe            what the keys are
//	edit|validate            the file in $EDITOR; check the files
//
// It is an sxh addition and a marked difference from Claude Code, which
// has no `claude config` (2.1.337 removed it; the word is a prompt
// there): docs/differences-from-cc.md. The command runs in the
// sxh-daemon binary (internal/settings/configcli), which links the
// settings package with the loader's validation; the client links no
// daemon package (ARCH-01). No daemon has to run.

// configSxhBinary is the variable that tells the command which sxh
// started it (configcli.EnvSxhBinary): `--restart` runs its `daemon
// restart`.
const configSxhBinary = "SXH_CONFIG_SXH_BINARY"

// configSummary is the command's line in `sxh --help`.
const configSummary = "path|init|get|set|unset|add|remove|list|keys|describe|edit|validate: read and change the settings files (sxh only)"

func configCommand() *cmdline.Command {
	return &cmdline.Command{
		Name: "config", Raw: true, Summary: configSummary,
		Run: func(p *cmdline.Parsed) int { return configCmd(p.Args) },
	}
}

// configRun runs `sxh-daemon config <args>` with this process's
// terminal (replaced in tests).
var configRun = func(bin string, args []string) error {
	cmd := exec.Command(bin, append([]string{"config"}, args...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = os.Environ()
	if exe, err := os.Executable(); err == nil {
		cmd.Env = append(cmd.Env, configSxhBinary+"="+exe)
	}
	return cmd.Run()
}

// configCmd runs `sxh config …` in the sxh-daemon binary and returns
// its exit status.
func configCmd(args []string) int {
	bin, err := daemonlink.FindDaemon()
	if err != nil {
		fmt.Fprintf(os.Stderr, "sxh: config: sxh-daemon not found next to sxh or on PATH: %v\n", err)
		return 1
	}
	if err := configRun(bin, args); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode()
		}
		fmt.Fprintf(os.Stderr, "sxh: config: %v\n", err)
		return 1
	}
	return 0
}
