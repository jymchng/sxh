package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// MCPCmd runs `sxh mcp …` (Claude Code's `claude mcp`) in the sxh-daemon
// binary, which links the settings reader and the built-in tools that
// "sxh mcp serve" offers; the client links no daemon package (ARCH-01).
// It needs no running daemon. Standard input, output and error are
// passed through, so "sxh mcp serve" speaks MCP over them and "sxh mcp
// add-json <name> -" reads its JSON from them. The exit status is the
// command's.
func MCPCmd(args []string) int {
	bin, err := daemonlink.FindDaemon()
	if err != nil {
		fmt.Fprintf(os.Stderr, "sxh: mcp: sxh-daemon not found next to sxh or on PATH: %v\n", err)
		return 1
	}
	// Ctrl+C reaches the child (same process group), which decides: "mcp
	// login" ends with status 130, "mcp serve" stops. This process only
	// waits for it.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)
	cmd := exec.Command(bin, append([]string{"mcp"}, args...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode()
		}
		fmt.Fprintf(os.Stderr, "sxh: mcp: %v\n", err)
		return 1
	}
	return 0
}
