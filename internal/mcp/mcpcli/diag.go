package mcpcli

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/mcp"
)

// mcpDocsURL is the help page the diagnostics name.
const mcpDocsURL = "https://code.claude.com/docs/en/mcp"

// diagScopes are the scopes of the diagnostics block, in Claude Code's
// order (a later scope that defines a server hides the warnings of an
// earlier one about it).
var diagScopes = []string{mcp.ScopeUser, mcp.ScopeProject, mcp.ScopeLocal, mcp.ScopeManaged, mcp.ScopeEnterprise}

func policyScope(scope string) bool { return scope == mcp.ScopeManaged || scope == mcp.ScopeEnterprise }

// conflict is a server defined in several scopes with different
// endpoints.
type conflict struct{ message, suggestion string }

// conflicts is Claude Code's check of the user, project and local
// scopes: a name whose command or URL differs between them.
func (e *Env) conflicts(v *view) []conflict {
	type place struct{ scope, sig, endpoint string }
	byName := map[string][]place{}
	var order []string
	for _, scope := range []string{mcp.ScopeUser, mcp.ScopeProject, mcp.ScopeLocal} {
		for _, d := range v.defs[scope] {
			if d.Entry == nil {
				continue
			}
			raw := d.Entry.Server
			x, _ := mcp.ExpandServer(raw, e.lookup)
			var sig, endpoint string
			if raw.URL != "" {
				sig, endpoint = "url:"+x.URL, mcp.MaskString(raw.URL)
			} else {
				b, _ := json.Marshal(append([]string{x.Command}, x.Args...))
				sig = "stdio:" + string(b)
				endpoint = mcp.MaskString(strings.Join(append([]string{raw.Command}, raw.Args...), " "))
			}
			if _, ok := byName[d.Name]; !ok {
				order = append(order, d.Name)
			}
			byName[d.Name] = append(byName[d.Name], place{scope, sig, endpoint})
		}
	}
	var out []conflict
	for _, name := range order {
		ps := byName[name]
		sigs := map[string]bool{}
		for _, p := range ps {
			sigs[p.sig] = true
		}
		if len(ps) < 2 || len(sigs) < 2 {
			continue
		}
		var where, cmds []string
		for _, p := range ps {
			where = append(where, fmt.Sprintf("%s (%s)", p.scope, p.endpoint))
			if c := e.command("mcp remove", name, "-s "+p.scope); c != "" {
				cmds = append(cmds, "`"+c+"`")
			}
		}
		c := conflict{message: fmt.Sprintf("Server %q is defined in multiple scopes with different endpoints: %s. OAuth tokens are stored per endpoint, so authenticating in one context will not carry over.", name, strings.Join(where, ", "))}
		if len(cmds) > 0 {
			c.suggestion = "Keep the correct endpoint and remove the others: " + strings.Join(cmds, " or ")
		} else {
			c.suggestion = "Keep the correct endpoint and remove the others from the scopes listed above."
		}
		out = append(out, c)
	}
	return out
}

// command is Claude Code's suggested command line, "" when the server
// name is not a plain word.
func (e *Env) command(cmd, name, extra string) string {
	for i, r := range name {
		word := r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
		if !word && (i == 0 || r != '.' && r != '@' && r != '-') {
			return ""
		}
	}
	if name == "" {
		return ""
	}
	return strings.TrimSpace("sxh " + cmd + " " + name + " " + extra)
}

// scopeDiagnostics are the diagnostics of each scope Claude Code shows:
// all errors; the warnings unless a later scope defines the server (a
// .mcp.json server only once approved) or, outside the policy scopes,
// managed-mcp.json has exclusive control or strictPluginOnlyCustomization
// locks MCP.
func scopeDiagnostics(v *view) map[string][]mcp.Diagnostic {
	defines := func(scope, name string) bool {
		for _, d := range v.defs[scope] {
			if d.Name == name {
				return scope != mcp.ScopeProject || (!v.pending[name] && !v.rejected[name])
			}
		}
		return false
	}
	out := map[string][]mcp.Diagnostic{}
	for i, scope := range diagScopes {
		for _, d := range v.diagnostics {
			if d.Scope != scope {
				continue
			}
			if !d.Fatal {
				if !policyScope(scope) && (v.enterprise || v.locked) {
					continue
				}
				hidden := false
				for _, later := range diagScopes[i+1:] {
					if d.Server != "" && defines(later, d.Server) {
						hidden = true
					}
				}
				if hidden {
					continue
				}
			}
			out[scope] = append(out[scope], d)
		}
	}
	return out
}

// diagnosticsBlock is Claude Code's "MCP config diagnostics" block of
// "mcp list" ("" when there is nothing to report).
func (e *Env) diagnosticsBlock(v *view) string {
	byScope := scopeDiagnostics(v)
	conflicts := e.conflicts(v)
	hasErrors, hasWarnings := false, len(conflicts) > 0
	for _, ds := range byScope {
		for _, d := range ds {
			if d.Fatal {
				hasErrors = true
			} else {
				hasWarnings = true
			}
		}
	}
	if !hasErrors && !hasWarnings {
		return ""
	}
	cols := 0
	if e.Term.StdoutTTY {
		cols = e.Term.Columns
	}
	dim := func(s string) string { return e.paint(colInactive, s) }
	// block wraps text at the width left by prefix; the next rows are
	// indented by the prefix's width.
	var lines []string
	block := func(prefix, text string) {
		indent := strings.Repeat(" ", ansi.StringWidth(prefix))
		rows := []string{text}
		if cols > 0 {
			rows = strings.Split(wrapText(text, max(cols-len(indent), 1)), "\n")
		}
		for i, r := range rows {
			if i == 0 {
				lines = append(lines, strings.TrimRight(prefix+r, " "))
			} else {
				lines = append(lines, strings.TrimRight(indent+r, " "))
			}
		}
	}
	tree := func(margin string, nodes []string) {
		for i, n := range nodes {
			glyph := "├"
			if i == len(nodes)-1 {
				glyph = "└"
			}
			block(margin+dim(glyph)+" ", n)
		}
	}
	icon := e.paint(colWarning, symWarning)
	if hasErrors {
		icon = e.paint(colError, symCross)
	}
	lines = append(lines, "")
	block("", e.bold("MCP config diagnostics")+" "+icon)
	lines = append(lines, "")
	link := mcpDocsURL
	if e.Term.StdoutTTY {
		link = "\x1b]8;;" + mcpDocsURL + "\x1b\\" + mcpDocsURL + "\x1b]8;;\x1b\\"
	}
	block("", dim("For help configuring MCP servers, see:")+" "+dim(link))
	for _, scope := range diagScopes {
		ds := byScope[scope]
		if len(ds) == 0 {
			continue
		}
		var errs, warns []mcp.Diagnostic
		files := map[string]bool{}
		for _, d := range ds {
			if d.Fatal {
				errs = append(errs, d)
			} else {
				warns = append(warns, d)
			}
			if d.File != "" {
				files[d.File] = true
			}
		}
		location := v.store.DescribeFile(scope)
		if len(files) == 1 {
			for f := range files {
				location = f
			}
		}
		lines = append(lines, "")
		tag := e.paint(colWarning, "[Has warnings]")
		if len(errs) > 0 {
			tag = e.paint(colError, "[Has errors]")
		}
		block("", tag+" "+mcp.ScopeLabel(scope))
		block("", dim("Location: ")+dim(location))
		detail := func(d mcp.Diagnostic) string {
			s := " "
			if d.File != location && d.File != "" {
				s += "(" + d.File + ") "
			}
			if d.Server != "" {
				s += "[" + d.Server + "] "
			}
			if d.Path != "" {
				s += d.Path + ": "
			}
			return dim(s + d.Text())
		}
		var nodes []string
		for _, d := range errs {
			nodes = append(nodes, e.paint(colError, "[Error]")+detail(d))
		}
		for _, d := range warns {
			nodes = append(nodes, e.paint(colWarning, "[Warning]")+detail(d))
		}
		tree(" ", nodes)
	}
	if len(conflicts) > 0 {
		lines = append(lines, "")
		block("", e.paint(colWarning, "[Conflicting scopes]"))
		var nodes []string
		for _, c := range conflicts {
			nodes = append(nodes, e.paint(colWarning, c.message), dim(c.suggestion))
		}
		tree("", nodes)
	}
	lines = append(lines, "")
	return strings.Join(lines, "\n")
}

func (e *Env) printDiagnostics(v *view) {
	if b := e.diagnosticsBlock(v); b != "" {
		fmt.Fprintln(e.Stdout, b)
	}
}
