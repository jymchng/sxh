// Package builtin provides the built-in tool set: filesystem tools, shell
// execution and git operations, all confined to the session workspace.
package builtin

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/workspace"
)

func schema(props string) json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":` + props + `,"additionalProperties":false}`)
}

// ShellConfig configures execute_shell.
type ShellConfig struct {
	Timeout        time.Duration
	MaxOutputBytes int64
	ExtraEnv       []string
}

// DefaultShellConfig matches the documented daemon defaults.
func DefaultShellConfig() ShellConfig {
	return ShellConfig{Timeout: 60 * time.Second, MaxOutputBytes: 1 << 20}
}

// RegisterAll installs the complete built-in tool set over the workspace.
func RegisterAll(reg *tools.Registry, ws *workspace.Workspace, cfg ShellConfig) error {
	git := workspace.NewGit(ws.Root())
	builtins := []tools.Tool{
		&readFile{ws: ws},
		&writeFile{ws: ws},
		&editFile{ws: ws},
		&listDirectory{ws: ws},
		&searchFiles{ws: ws},
		&searchText{ws: ws},
		&executeShell{ws: ws, cfg: cfg},
		&gitStatus{git: git},
		&gitDiff{git: git},
		&gitCommit{git: git},
		&createWorktree{git: git, ws: ws},
		&removeWorktree{git: git, ws: ws},
	}
	for _, t := range builtins {
		if err := reg.Register(t); err != nil {
			return fmt.Errorf("builtin: register %s: %w", t.Definition().Name, err)
		}
	}
	return nil
}

// arg decodes tool input JSON strictly.
func arg(input json.RawMessage, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(input))
	dec.DisallowUnknownFields()
	return dec.Decode(dst)
}

// RegistryFor builds a fresh tool registry over one workspace. Tools are
// workspace-bound by construction, so each session execution gets its own
// registry; the definitions are identical for every session.
func RegistryFor(ws *workspace.Workspace, cfg ShellConfig) (*tools.Registry, error) {
	reg := tools.NewRegistry()
	if err := RegisterAll(reg, ws, cfg); err != nil {
		return nil, err
	}
	return reg, nil
}

// Definitions returns the built-in tool descriptors without binding a
// workspace (protocol: tools.list). It always matches RegisterAll.
func Definitions() []tools.Definition {
	tmp, err := os.MkdirTemp("", "sxh-defs-*")
	if err != nil {
		return nil
	}
	defer os.RemoveAll(tmp)
	ws, err := workspace.New(tmp)
	if err != nil {
		return nil
	}
	reg := tools.NewRegistry()
	if err := RegisterAll(reg, ws, DefaultShellConfig()); err != nil {
		return nil
	}
	return reg.List()
}

// DefinitionNames lists built-in tool names.
func DefinitionNames() []string {
	out := []string{}
	for _, d := range Definitions() {
		out = append(out, d.Name)
	}
	return out
}
