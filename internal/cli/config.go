package cli

import (
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/config"
)

// configVerbs are the `sxh config <verb>` actions. To add one, register
// a function here; it receives the arguments after the verb and exits
// through fatal on failure.
var configVerbs = map[string]func(args []string){
	"validate": configValidate,
}

func configUsage() string {
	verbs := make([]string, 0, len(configVerbs))
	for v := range configVerbs {
		verbs = append(verbs, v)
	}
	sort.Strings(verbs)
	return "usage: sxh config " + strings.Join(verbs, "|") + " [flags]   (sxh config validate [--config FILE])"
}

// configCmd dispatches `sxh config <verb> [args]`. For compatibility
// with the previous CLI, flags may also precede the verb:
// `sxh config --config FILE validate`.
func configCmd(args []string) {
	var lead []string
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		// A leading flag and, unless written -flag=value, its value.
		n := 1
		if !strings.Contains(args[0], "=") && len(args) >= 2 {
			n = 2
		}
		lead, args = append(lead, args[:n]...), args[n:]
	}
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, configUsage())
		os.Exit(2)
	}
	run, ok := configVerbs[args[0]]
	if !ok {
		fmt.Fprintln(os.Stderr, configUsage())
		os.Exit(2)
	}
	run(append(lead, args[1:]...))
}

// configValidate loads the daemon configuration the way sxh-daemon does
// (flag, SXH_CONFIG, the default file; then the environment) and reports
// whether it is valid, without contacting the daemon.
func configValidate(args []string) {
	fs := flag.NewFlagSet("config validate", flag.ExitOnError)
	path := fs.String("config", "", "configuration file (default: $SXH_CONFIG, then "+config.DefaultPath()+")")
	_ = fs.Parse(args)
	resolved := config.ResolvePath(*path)
	cfg, err := config.LoadRuntime(resolved, nil)
	if err != nil {
		fatal("invalid: %v", err)
	}
	if resolved == "" {
		fmt.Println("configuration OK (no configuration file: built-in defaults and environment)")
	} else {
		fmt.Println("configuration OK:", resolved)
	}
	if cfg.Unconfigured() {
		fmt.Println("warning:", config.UnconfiguredMessage())
	}
}
