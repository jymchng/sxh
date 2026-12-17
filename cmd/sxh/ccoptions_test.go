package main

import (
	"os"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/cli/cmdline"
)

// sxhAdditions are sxh's own options and commands (docs/cc-parity/cli-flags.md
// "sxh additions"); none duplicates one of Claude Code's.
var sxhAdditions = map[string]bool{
	"sxh --daemon-settings": true, "sxh --include-sxh-events": true, "sxh --linear": true, "sxh --motion": true,
	"sxh --no-autostart": true, "sxh --no-shell-env": true, "sxh --profile": true, "sxh --reduced-motion": true,
	"sxh --role": true, "sxh --socket": true, "sxh --theme": true, "sxh --workspace": true,
	"sxh --agent-teams": true, "sxh --trust-workspace": true, "sxh --screen-reader": true, "sxh --config": true,
	// Claude Code's usage "respawn <id>|--all" reads --all as a word;
	// sxh declares it as the option it is.
	"sxh respawn --all": true,
	// Claude Code 2.1.347's hidden option (D347-05); the record is 2.1.341's.
	"sxh auth login --organization-gateway": true,
}

// sxhCommands are sxh's own commands (with their subcommands). "config"
// is one by owner decision (2026-12-12, plan.md D22): Claude Code
// 2.1.337 removed `claude config` and reads the word as a prompt, so
// the command is a marked difference (docs/differences-from-cc.md).
var sxhCommands = map[string]bool{
	"config": true, "daemon": true, "events": true, "instructions": true, "memory": true, "message": true, "peers": true,
	"permission": true, "profile": true, "session": true, "turn": true, "version": true, "worker": true,
}

// ccCommandsOutsideRecord are Claude Code commands the option record
// cannot hold: `claude self-hosted-runner` is hidden and parses its own
// argv (2.1.337 bundle; live 2.1.346, captures/cc-2.1.346/p8-headless-cli),
// so no --help page lists it. sxh has it up to where Anthropic's service
// begins (fleetflags.go, OWN-038).
var ccCommandsOutsideRecord = map[string]bool{"self-hosted-runner": true}

// sxhSubcommands are sxh's own subcommands of Claude Code's commands.
var sxhSubcommands = map[string]bool{
	// Store and remove a provider's API key (AUTH-01).
	"sxh auth set": true, "sxh auth remove": true,
}

// TestOptionsMatchClaudeCode: every option and command of Claude Code
// 2.1.341 (root, hidden ones included, and each subcommand but mcp and
// plugin, which their packages check, and auto-mode,
// which internal/cli checks) is sxh's, and sxh has no other
// but its documented additions.
func TestOptionsMatchClaudeCode(t *testing.T) {
	f, err := os.Open("../../docs/cc-parity/cc-2.1.341-options.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cc, err := cmdline.ReadOptionRecord(f)
	if err != nil {
		t.Fatal(err)
	}
	root := rootCommand()
	root.Link()
	sx := cmdline.OptionSets(root, "sxh", "sxh mcp", "sxh plugin", "sxh auto-mode")
	for p := range cc {
		// Checked by their packages.
		if strings.HasPrefix(p, "sxh mcp") || strings.HasPrefix(p, "sxh plugin") || strings.HasPrefix(p, "sxh auto-mode") {
			delete(cc, p)
		}
	}
	problems := cmdline.CompareOptions(cc, sx, "sxh", func(path, flag string) bool {
		if flag == "" {
			return sxhCommands[strings.Fields(path)[1]] || sxhSubcommands[path] || ccCommandsOutsideRecord[strings.Fields(path)[1]]
		}
		return sxhAdditions[path+" "+flag]
	})
	for a := range sxhAdditions {
		i := strings.LastIndex(a, " ")
		if !sx[a[:i]][a[i+1:]] {
			problems = append(problems, "stale sxh addition: "+a)
		}
	}
	for c := range sxhCommands {
		if _, ok := sx["sxh "+c]; !ok {
			problems = append(problems, "stale sxh command: "+c)
		}
	}
	for c := range sxhSubcommands {
		if _, ok := sx[c]; !ok {
			problems = append(problems, "stale sxh subcommand: "+c)
		}
	}
	for _, p := range problems {
		t.Error(p)
	}
}
