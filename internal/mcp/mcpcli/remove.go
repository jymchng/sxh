package mcpcli

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/settings"
)

// notFound is Claude Code's message for a name no scope has: a close
// name, the configured names (eight at most), or how to add one.
func notFound(name string, names []string) string {
	sorted := append([]string(nil), names...)
	sort.Strings(sorted)
	if s := closestName(name, sorted, 2); s != "" {
		return fmt.Sprintf("No MCP server named \"%s\". Did you mean \"%s\"? Run `sxh mcp list` to see all.", name, s)
	}
	if len(sorted) == 0 {
		return fmt.Sprintf("No MCP server named \"%s\". Run `sxh mcp add` to add one.", name)
	}
	const most = 8
	more := ""
	if len(sorted) > most {
		more = fmt.Sprintf(" (and %d more — run `sxh mcp list` to see all)", len(sorted)-most)
		sorted = sorted[:most]
	}
	return fmt.Sprintf("No MCP server named \"%s\". Configured servers: %s%s", name, strings.Join(sorted, ", "), more)
}

const awaitingApproval = ".mcp.json servers are awaiting approval — run `sxh` in this directory to review them."

// notFoundPending adds the note about .mcp.json servers that wait for
// approval.
func notFoundPending(name string, names []string, pending bool) string {
	if pending && len(names) == 0 {
		return fmt.Sprintf("No MCP server named \"%s\". %s", name, awaitingApproval)
	}
	msg := notFound(name, names)
	if pending {
		msg += " (" + awaitingApproval + ")"
	}
	return msg
}

// forgetCredentials removes the OAuth grant and client secret of a
// removed remote server.
func (e *Env) forgetCredentials(name string, raw []byte) {
	if e.Tokens == nil || raw == nil {
		return
	}
	entry, err := mcp.ParseEntry(raw)
	if err != nil || (entry.Type != "http" && entry.Type != "sse") {
		return
	}
	cfg := mcp.ServerConfig{Name: name, MCPServer: config.MCPServer{Type: entry.Type, URL: entry.Server.URL}}
	_ = e.Tokens.Delete(mcp.TokenKey(cfg))
	_ = e.Tokens.Delete(mcp.ClientSecretKey(cfg))
	if expanded, _ := mcp.ExpandServer(entry.Server, nil); expanded.URL != entry.Server.URL {
		cfg.URL = expanded.URL
		_ = e.Tokens.Delete(mcp.TokenKey(cfg))
		_ = e.Tokens.Delete(mcp.ClientSecretKey(cfg))
	}
}

func cmdRemove(_ context.Context, p parsed, e *Env) error {
	name := p.args[0]
	st := e.store()
	if p.set["scope"] {
		scope, err := mcp.ParseScope(p.value("scope"))
		if err != nil {
			return e.failX(err.Error())
		}
		raw := st.Entry(scope, name)
		if err := st.Remove(name, scope); err != nil {
			return e.failX(err.Error())
		}
		e.forgetCredentials(name, raw)
		e.ink(e.Stdout, e.ok(fmt.Sprintf("Removed MCP server %s from %s config", name, scope))+"\nFile modified: "+st.DescribeFile(scope))
		return nil
	}
	var found []string
	for _, scope := range []string{mcp.ScopeLocal, mcp.ScopeProject, mcp.ScopeUser} {
		if st.Has(scope, name) {
			found = append(found, scope)
		}
	}
	switch len(found) {
	case 0:
		v := e.load()
		if s, ok := v.find(name); ok && (s.Scope == mcp.ScopeEnterprise || s.Scope == mcp.ScopeManaged) {
			where := "managed settings"
			if s.Scope == mcp.ScopeEnterprise {
				where = mcp.ScopeLabel(mcp.ScopeEnterprise)
			}
			return e.failX(fmt.Sprintf("MCP server \"%s\" is provided by your organization (%s) and cannot be removed locally.", name, where))
		}
		var names []string
		for _, scope := range []string{mcp.ScopeLocal, mcp.ScopeProject, mcp.ScopeUser} {
			names = append(names, st.Names(scope)...)
		}
		return e.failX(notFound(name, names))
	case 1:
		scope := found[0]
		raw := st.Entry(scope, name)
		if err := st.Remove(name, scope); err != nil {
			return e.failX(err.Error())
		}
		e.forgetCredentials(name, raw)
		e.ink(e.Stdout, e.ok(fmt.Sprintf("Removed MCP server \"%s\" from %s config", name, scope))+"\nFile modified: "+st.DescribeFile(scope))
		return nil
	}
	fmt.Fprintln(e.Stderr, e.cross(fmt.Sprintf("MCP server \"%s\" exists in multiple scopes:", name)))
	for _, scope := range found {
		fmt.Fprintf(e.Stderr, "  - %s (%s)\n", mcp.ScopeLabel(scope), st.DescribeFile(scope))
	}
	fmt.Fprint(e.Stderr, "\nTo remove from a specific scope, use:\n")
	for _, scope := range found {
		fmt.Fprintf(e.Stderr, "  sxh mcp remove %s -s %s\n", name, scope)
	}
	return exitError{1}
}

func cmdReset(_ context.Context, e *Env) error {
	st := e.store()
	if err := st.ResetProjectChoices(); err != nil {
		return e.fail(e.crossAlt("Failed to reset project choices: legacy approvals in ~/.sxh.json could not be cleared (is the file writable?). Nothing was changed.", "Error: "))
	}
	if e.LocalSettings != nil {
		path := e.LocalSettings(st.Project)
		for _, key := range []string{"enabledMcpjsonServers", "disabledMcpjsonServers", "enableAllProjectMcpServers"} {
			if _, err := os.Stat(path); err != nil {
				break
			}
			if _, err := settings.RemoveMember(path, key); err != nil {
				return e.fail(e.crossAlt(fmt.Sprintf("Failed to reset project choices: %v (legacy approvals in ~/.sxh.json were cleared; local settings were not)", err), "Error: "))
			}
		}
	}
	lines := []string{e.ok("Project-scoped (.mcp.json) server approvals and rejections stored for this project have been reset.")}
	v := e.load()
	var approved, rejected []string
	pending := 0
	for _, s := range v.servers {
		if s.Scope != mcp.ScopeProject {
			continue
		}
		switch {
		case v.pending[s.Name]:
			pending++
		case v.rejected[s.Name]:
			rejected = append(rejected, s.Name)
		case !v.off[s.Name]:
			approved = append(approved, s.Name)
		}
	}
	if len(approved) > 0 {
		lines = append(lines, serverList(approved, "is still approved by other settings and will connect automatically without prompting.", "are still approved by other settings and will connect automatically without prompting."))
	}
	if len(rejected) > 0 {
		lines = append(lines, serverList(rejected, "remains rejected by other settings and will not prompt.", "remain rejected by other settings and will not prompt."))
	}
	if pending > 0 {
		lines = append(lines, "You will be prompted for approval next time you start sxh.")
	}
	e.ink(e.Stdout, strings.Join(lines, "\n"))
	return nil
}

func serverList(names []string, one, many string) string {
	if len(names) == 1 {
		return fmt.Sprintf("1 server (%s) %s", names[0], one)
	}
	return fmt.Sprintf("%d servers (%s) %s", len(names), strings.Join(names, ", "), many)
}
