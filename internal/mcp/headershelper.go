package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/sxhhome"
)

// HeadersHelperTimeout bounds one run of a server's headersHelper.
var HeadersHelperTimeout = 30 * time.Second

// runHeadersHelper runs a remote server's "headersHelper" command, as
// Claude Code does: through the shell, from the user's sxh directory,
// with the server's name and URL in CLAUDE_CODE_MCP_SERVER_NAME and
// CLAUDE_CODE_MCP_SERVER_URL (and SXH_MCP_SERVER_NAME / _URL). Its
// standard output is a JSON object of string values; those headers
// replace the static ones of the same name.
func runHeadersHelper(ctx context.Context, cfg ServerConfig) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(ctx, HeadersHelperTimeout)
	defer cancel()
	shell, flag := "/bin/sh", "-c"
	if runtime.GOOS == "windows" {
		shell, flag = "cmd", "/C"
	}
	cmd := exec.CommandContext(ctx, shell, flag, cfg.HeadersHelper)
	if dir := sxhhome.Dir(); dir != "" {
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			cmd.Dir = dir
		}
	}
	cmd.Env = append(os.Environ(),
		"CLAUDE_CODE_MCP_SERVER_NAME="+cfg.Name, "CLAUDE_CODE_MCP_SERVER_URL="+cfg.URL,
		"SXH_MCP_SERVER_NAME="+cfg.Name, "SXH_MCP_SERVER_URL="+cfg.URL)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("Error getting headers from headersHelper: %s", msg)
	}
	var raw map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &raw); err != nil {
		return nil, fmt.Errorf("Error getting headers from headersHelper: the output is not a JSON object")
	}
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("Error getting headers from headersHelper: the value of %q is not a string", k)
		}
		out[k] = s
	}
	return out, nil
}

// withHelperHeaders is cfg's headers with those of its headersHelper.
func withHelperHeaders(ctx context.Context, cfg ServerConfig) (map[string]string, error) {
	if cfg.HeadersHelper == "" {
		return cfg.Headers, nil
	}
	if cfg.HeadersHelperRefused != "" {
		return nil, fmt.Errorf("headersHelper not run: %s", cfg.HeadersHelperRefused)
	}
	dyn, err := runHeadersHelper(ctx, cfg)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(cfg.Headers)+len(dyn))
	for k, v := range cfg.Headers {
		out[k] = v
	}
	for k, v := range dyn {
		out[k] = v
	}
	return out, nil
}
