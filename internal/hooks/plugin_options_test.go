package hooks

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Plugin options in hooks, as Claude Code 2.1.351 runs them (capture
// cc-2.1.351/r2-plugopts/hooks-skills.txt).
func TestPluginHookOptions(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "log.txt")
	opts := map[string]string{"region": "eu", "api_token": "tok1"}
	r := &Runner{}
	run := func(h Hook) Outcome {
		h.Event, h.Plugin, h.PluginMarketplace, h.Options = UserPromptSubmit, "optp", "optm", opts
		return r.Run(context.Background(), h, dir, Payload{})
	}
	// Exec form: substituted; the environment has the options.
	o := run(Hook{Command: "sh", Args: []string{"-c", `echo "region=$1 tok=$2 env=$CLAUDE_PLUGIN_OPTION_REGION/$SXH_PLUGIN_OPTION_API_TOKEN" > "$3"`, "x", "${user_config.region}", "${user_config.api_token}", log}})
	if o.ExitCode != 0 {
		t.Fatalf("exec form: %+v", o)
	}
	if b, _ := os.ReadFile(log); string(b) != "region=eu tok=tok1 env=eu/tok1\n" {
		t.Fatalf("log = %q", b)
	}
	// Exec form naming an option without a saved value.
	o = run(Hook{Command: "sh", Args: []string{"-c", "true", "${user_config.level}"}})
	if want := `Failed to run: Plugin option "level" isn't set. Open /plugin manage to configure it, or check that the plugin's userConfig schema declares "level".`; o.ExitCode != 1 || o.Stderr != want {
		t.Fatalf("unset: %d %q", o.ExitCode, o.Stderr)
	}
	// Shell form naming one: refused.
	o = run(Hook{Command: "echo ${user_config.region}"})
	if o.ExitCode != 1 || !strings.HasPrefix(o.Stderr, "Failed to run: Hook from plugin optp@optm references ${user_config.*} in a shell-form command. The substituted value would be re-parsed by the shell. Use exec form instead — ") ||
		!strings.HasSuffix(o.Stderr, "or read $CLAUDE_PLUGIN_OPTION_<KEY> from the hook's environment. Command: echo ${user_config.region}") {
		t.Fatalf("shell form: %d %q", o.ExitCode, o.Stderr)
	}
	// Not a plugin's hook: nothing changes.
	o = r.Run(context.Background(), Hook{Event: UserPromptSubmit, Command: "echo '${user_config.region}'"}, dir, Payload{})
	if o.ExitCode != 0 || strings.TrimSpace(o.Stdout) != "${user_config.region}" {
		t.Fatalf("settings hook: %+v", o)
	}
}
