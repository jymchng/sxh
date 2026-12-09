package plugincli

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/sxh-io/sxh/internal/plugins/market"
)

// `sxh plugin init` and `sxh plugin tag`, as Claude Code 2.1.339's
// `claude plugin init` and `claude plugin tag` (outputs and scaffold
// captured from it).

const skillTemplate = `---
name: %s
description: TODO — describe WHEN Claude should use this. Include trigger phrases users
  might say ("do X", "set up Y", "review Z"). Be specific; this string is what Claude
  matches the user's request against.
---

# %s

TODO: what this skill does, and the steps Claude should take.
`

const agentTemplate = `---
name: example
description: TODO — when should Claude delegate to this subagent?
tools:
  - Read
  - Grep
---

TODO: system prompt for the subagent.
`

const hookHandlerTemplate = `#!/usr/bin/env bun
// SessionStart hook handler. Reads the event from stdin, writes a JSON result
// to stdout. Swap "bun" for "node" or "python3" in hooks/hooks.json if your
// users' environment lacks bun.
const input = await new Response(Bun.stdin.stream()).text()
const event = JSON.parse(input)
process.stdout.write(JSON.stringify({}))
`

const outputStyleTemplate = `---
name: %s
description: TODO — one line shown in the Output style picker in /config
force-for-plugin: true
keep-coding-instructions: true
---

TODO: the style prompt. This is appended to Claude's system prompt while the
style is active. With force-for-plugin: true, the style applies automatically
when this plugin is enabled.
`

const channelServerTemplate = `#!/usr/bin/env bun
/**
 * %[1]s channel server — stdio MCP server implementing the channel contract.
 * See https://code.claude.com/docs/en/channels-reference.
 */
import { Server } from '@modelcontextprotocol/sdk/server/index.js'
import { StdioServerTransport } from '@modelcontextprotocol/sdk/server/stdio.js'
import {
  CallToolRequestSchema,
  ListToolsRequestSchema,
} from '@modelcontextprotocol/sdk/types.js'

const mcp = new Server(
  { name: '%[1]s', version: '0.1.0' },
  {
    capabilities: {
      tools: {},
      // Required: presence of this key registers the channel notification
      // listener on Claude's side.
      experimental: { 'claude/channel': {} },
    },
    instructions:
      "Events from %[1]s arrive as <channel source=\"%[1]s\" ...>. Anything " +
      "you want the sender to see must go through the reply tool — your " +
      "transcript output never reaches the channel.",
  },
)

mcp.setRequestHandler(ListToolsRequestSchema, async () => ({
  tools: [
    {
      name: 'reply',
      description: 'Send a message back to the %[1]s channel.',
      inputSchema: {
        type: 'object',
        properties: { text: { type: 'string' } },
        required: ['text'],
      },
    },
  ],
}))

mcp.setRequestHandler(CallToolRequestSchema, async req => {
  const args = (req.params.arguments ?? {}) as Record<string, unknown>
  if (req.params.name === 'reply') {
    // TODO: deliver args.text to the external service.
    return { content: [{ type: 'text', text: 'sent' }] }
  }
  return { content: [{ type: 'text', text: 'unknown tool' }], isError: true }
})

// TODO: when the external service has an inbound event, push it to Claude:
//
//   await mcp.notification({
//     method: 'notifications/claude/channel',
//     params: {
//       content: 'the event body',
//       meta: { chat_id: '...', sender: '...' },
//     },
//   })
//
// Each meta key becomes an attribute on the <channel> tag. Keys must be
// identifiers (letters/digits/underscores) — others are silently dropped.

await mcp.connect(new StdioServerTransport())
`

// withComponents are the values of `init --with`.
var withComponents = []string{"skills", "agents", "hooks", "mcp", "lsp", "output-style", "channel"}

var kebabRE = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// ordered is a JSON object that keeps the order of its members.
type ordered []member

type member struct {
	k string
	v any
}

func (o ordered) MarshalJSON() ([]byte, error) {
	var b strings.Builder
	b.WriteByte('{')
	for i, m := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(m.k)
		v, err := json.Marshal(m.v)
		if err != nil {
			return nil, err
		}
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return []byte(b.String()), nil
}

func jsonFile(v any) string {
	b, _ := json.MarshalIndent(v, "", "  ")
	return strings.NewReplacer(`\u003c`, "<", `\u003e`, ">", `\u0026`, "&").Replace(string(b)) + "\n"
}

func gitConfig(key string) string {
	out, err := exec.Command("git", "config", key).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// tilde shows a path below the home directory as "~/…".
func tilde(p string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(p, home+string(filepath.Separator)) {
		return "~" + p[len(home):]
	}
	return p
}

func (c *cli) warnings(list []string) {
	if len(list) == 0 {
		return
	}
	fmt.Fprintf(c.out, "⚠ Found %d warning%s:\n\n", len(list), plural(len(list)))
	for _, w := range list {
		fmt.Fprintf(c.out, "  %s %s\n", pointer, w)
	}
	fmt.Fprintln(c.out)
}

func (c *cli) init(args []string) int {
	o, err := parse(args, map[string]string{
		"--author": "author=", "--author-email": "email=", "--description": "description=",
		"-f": "force", "--force": "force", "--with": "with...",
	})
	if err != nil || o.bools["help"] || len(o.pos) != 1 {
		return c.usage("Usage: sxh plugin init|new [options] <name>\n\nScaffold a new plugin at ~/.sxh/skills/<name>/ (auto-loads next session as\n<name>@skills-dir)\n\nOptions:\n  --author <name>         Author name (default: git config user.name)\n  --author-email <email>  Author email (default: git config user.email)\n  --description <text>    Manifest description\n  -f, --force             Overwrite an existing .claude-plugin/ at the target\n  -h, --help              Display help for command\n  --with <components...>  Also scaffold: skills, agents, hooks, mcp, lsp,\n                          output-style, channel")
	}
	name := o.pos[0]
	switch {
	case name == "." || strings.Contains(name, "..") || strings.ContainsAny(name, `/\`):
		return c.fail(`Invalid plugin name %q: Plugin name cannot contain path separators (/ or \), ".." sequences, or be "."`, name)
	case strings.ContainsAny(name, " \t\n"):
		return c.fail(`Invalid plugin name %q: Plugin name cannot contain spaces. Use kebab-case (e.g., "my-plugin")`, name)
	}
	has := map[string]bool{}
	for _, w := range o.multi["with"] {
		for _, part := range strings.Split(w, ",") {
			if part == "" {
				continue
			}
			known := false
			for _, k := range withComponents {
				known = known || k == part
			}
			if !known {
				return c.fail("Unknown --with component %q. Valid: %s", part, strings.Join(withComponents, ", "))
			}
			has[part] = true
		}
	}
	dir := filepath.Join(c.userDir, "skills", name)
	if _, err := os.Stat(filepath.Join(dir, ".claude-plugin")); err == nil && !o.bools["force"] {
		return c.fail("%s already exists. Use --force to overwrite.", filepath.Join(dir, ".claude-plugin"))
	}
	author, email := o.vals["author"], o.vals["email"]
	if author == "" {
		author = gitConfig("user.name")
	}
	if email == "" && author != "" && o.vals["author"] == "" {
		email = gitConfig("user.email")
	}
	var warns []string
	if !kebabRE.MatchString(name) {
		warns = append(warns, fmt.Sprintf(`name: Plugin name %q is not kebab-case. Claude Code accepts it, but the Claude.ai marketplace sync requires kebab-case (lowercase letters, digits, and hyphens only, e.g., "my-plugin").`, name))
	}
	if author == "" {
		warns = append(warns, "author: No author information provided. Consider adding author details for plugin attribution")
	}
	manifest := ordered{
		{"$schema", "https://anthropic.com/claude-code/plugin.schema.json"},
		{"name", name}, {"version", "0.1.0"},
		{"description", orDefault(o.vals["description"], "TODO: describe what this plugin provides")},
	}
	if author != "" {
		a := ordered{{"name", author}}
		if email != "" {
			a = append(a, member{"email", email})
		}
		manifest = append(manifest, member{"author", a})
	}
	manifest = append(manifest, member{"skills", []string{"./"}})
	if has["channel"] {
		manifest = append(manifest, member{"channels", []any{ordered{{"server", name}, {"displayName", name}}}})
	}
	files := map[string]string{
		filepath.Join(".claude-plugin", "plugin.json"): jsonFile(manifest),
		"SKILL.md": fmt.Sprintf(skillTemplate, name, name),
	}
	if has["skills"] {
		files[filepath.Join("skills", "example", "SKILL.md")] = fmt.Sprintf(skillTemplate, "example", "example")
	}
	if has["agents"] {
		files[filepath.Join("agents", "example.md")] = agentTemplate
	}
	if has["hooks"] {
		files[filepath.Join("hooks", "hooks.json")] = jsonFile(ordered{{"hooks", ordered{{"SessionStart", []any{
			ordered{{"hooks", []any{ordered{{"type", "command"}, {"command", `bun "${CLAUDE_PLUGIN_ROOT}/hooks-handlers/on-session-start.ts"`}}}}},
		}}}}})
		files[filepath.Join("hooks-handlers", "on-session-start.ts")] = hookHandlerTemplate
	}
	switch {
	case has["channel"]:
		files[".mcp.json"] = jsonFile(ordered{{"mcpServers", ordered{{name, ordered{
			{"command", "bun"}, {"args", []string{"run", "--cwd", "${CLAUDE_PLUGIN_ROOT}", "--shell=bun", "--silent", "start"}},
		}}}}})
		files["package.json"] = jsonFile(ordered{
			{"name", "claude-channel-" + name}, {"version", "0.1.0"}, {"type", "module"},
			{"scripts", ordered{{"start", "bun install --no-summary && bun server.ts"}}},
			{"dependencies", ordered{{"@modelcontextprotocol/sdk", "^1.0.0"}}},
		})
		files["server.ts"] = fmt.Sprintf(channelServerTemplate, name)
	case has["mcp"]:
		files[".mcp.json"] = jsonFile(ordered{{"mcpServers", ordered{
			{"example-remote", ordered{{"type", "http"}, {"url", "https://example.com/mcp"}}},
			{"example-local", ordered{{"command", "npx"}, {"args", []string{"<your-mcp-server-package>"}}}},
		}}})
	}
	if has["lsp"] {
		files[".lsp.json"] = jsonFile(ordered{{"example", ordered{
			{"command", "example-language-server"}, {"args", []string{"--stdio"}},
			{"extensionToLanguage", ordered{{".example", "example"}}},
		}}})
	}
	if has["output-style"] {
		files[filepath.Join("output-styles", name+".md")] = fmt.Sprintf(outputStyleTemplate, name)
	}
	for rel, text := range files {
		p := filepath.Join(dir, rel)
		if rel != filepath.Join(".claude-plugin", "plugin.json") {
			if _, err := os.Stat(p); err == nil {
				continue // the user's own file stays
			}
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return c.fail("%v", err)
		}
		mode := os.FileMode(0o644)
		if strings.HasSuffix(rel, ".ts") {
			mode = 0o755
		}
		if err := os.WriteFile(p, []byte(text), mode); err != nil {
			return c.fail("%v", err)
		}
	}
	c.warnings(warns)
	c.ok("Created plugin %q at %s", name, tilde(dir))
	fmt.Fprintf(c.out, "  It will auto-load next session as %s@skills-dir. Run /reload-plugins to load it now.\n", name)
	fmt.Fprintf(c.out, "  Disable: sxh plugin disable %s@skills-dir. Remove: delete the directory.\n", name)
	return 0
}

// gitIn runs git in a folder and returns its output and exit status.
func gitIn(dir string, args ...string) (string, int) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	text := strings.Join(strings.Fields(string(out)), " ")
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return text, ee.ExitCode()
		}
		return err.Error(), 1
	}
	return strings.TrimSpace(string(out)), 0
}

func (c *cli) tag(args []string) int {
	o, err := parse(args, map[string]string{
		"--dry-run": "dry", "-f": "force", "--force": "force", "-m": "message=", "--message": "message=",
		"--push": "push", "--remote": "remote=",
	})
	if err != nil || o.bools["help"] || len(o.pos) > 1 {
		return c.usage("Usage: sxh plugin tag [options] [path]\n\nCreate a {name}--v{version} git tag for a plugin release, validating that\nplugin.json and any enclosing marketplace entry agree\n\nOptions:\n  --dry-run            Print what would be tagged without creating it\n  -f, --force          Skip the dirty-working-tree and tag-already-exists checks\n  -h, --help           Display help for command\n  -m, --message <msg>  Tag annotation message (use %s for the version)\n  --push               Push the tag to --remote after creating it\n  --remote <name>      Remote to push to with --push (default: \"origin\")")
	}
	dir := c.cwd
	if len(o.pos) == 1 {
		dir = o.pos[0]
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(c.cwd, dir)
		}
	}
	dir = filepath.Clean(dir)
	manifestPath := filepath.Join(dir, ".claude-plugin", "plugin.json")
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return c.fail("No plugin manifest found. Expected %s.", manifestPath)
	}
	var man struct {
		Name        string          `json:"name"`
		Version     string          `json:"version"`
		Description string          `json:"description"`
		Author      json.RawMessage `json:"author"`
	}
	if err := json.Unmarshal(raw, &man); err != nil {
		return c.fail("%s is not valid JSON: %v", manifestPath, err)
	}
	if man.Name == "" {
		return c.fail("%s has no \"name\".", manifestPath)
	}
	if man.Description == "" {
		fmt.Fprintln(c.out, "⚠ .claude-plugin/plugin.json: No description provided. Adding a description helps users understand what your plugin does")
	}
	if len(man.Author) == 0 {
		fmt.Fprintln(c.out, "⚠ .claude-plugin/plugin.json: No author information provided. Consider adding author details for plugin attribution")
	}
	top, code := gitIn(dir, "rev-parse", "--show-toplevel")
	if code != 0 {
		return c.fail("%s is not inside a git repository.", dir)
	}
	version, from := man.Version, "plugin.json"
	// An enclosing marketplace that lists the plugin must agree.
	if mm, err := market.ReadManifest(top); err == nil {
		if e, ok := mm.Find(man.Name); ok && e.Version != "" {
			switch {
			case version == "":
				version, from = e.Version, "marketplace.json"
			case e.Version != version:
				return c.fail("Version mismatch: plugin.json says %s but the marketplace entry for %q says %s. Make them agree, then tag again.", version, man.Name, e.Version)
			}
		}
	}
	if version == "" {
		return c.fail("%s has no \"version\". Add one, then tag again.", manifestPath)
	}
	tag := man.Name + "--v" + version
	remote := orDefault(o.vals["remote"], "origin")
	message := man.Name + " " + version
	if m := o.vals["message"]; m != "" {
		message = strings.ReplaceAll(m, "%s", version)
	}
	if !o.bools["force"] {
		rel, _ := filepath.Rel(top, dir)
		statusArgs := []string{"status", "--porcelain"}
		if rel != "." && rel != "" {
			statusArgs = append(statusArgs, "--", rel)
		}
		if out, _ := gitIn(top, statusArgs...); out != "" {
			var names []string
			for _, line := range strings.Split(out, "\n") {
				if len(line) > 3 {
					names = append(names, strings.TrimSpace(line[3:]))
				}
			}
			return c.fail("Uncommitted changes affecting this release — commit them first so the tag points at the version you intend to release (or use --force):   %s", strings.Join(names, "   "))
		}
		if _, code := gitIn(top, "rev-parse", "-q", "--verify", "refs/tags/"+tag); code == 0 {
			return c.fail("Tag %q already exists locally. Bump the version in plugin.json, or re-run with --force to move the tag.", tag)
		}
	}
	fmt.Fprintf(c.out, "Plugin:  %s\nVersion: %s (from %s)\nTag:     %s\n\n", man.Name, version, from, tag)
	pushCmd := fmt.Sprintf("git -C %s push %s refs/tags/%s", top, remote, tag)
	if o.bools["dry"] {
		c.ok("Dry run — would create tag %s at HEAD in %s", tag, top)
		fmt.Fprintf(c.out, "  git -C %s tag -a %s -m %q\n  %s\n", top, tag, message, pushCmd)
		return 0
	}
	tagArgs := []string{"tag", "-a", tag, "-m", message}
	if o.bools["force"] {
		tagArgs = append(tagArgs, "-f")
	}
	if out, code := gitIn(top, tagArgs...); code != 0 {
		return c.fail("git tag failed (exit %d): %s", code, out)
	}
	if o.bools["push"] {
		pushArgs := []string{"push", remote, "refs/tags/" + tag}
		if o.bools["force"] {
			pushArgs = append(pushArgs, "--force")
		}
		if out, code := gitIn(top, pushArgs...); code != 0 {
			return c.fail("Tag created locally but push failed (exit %d): %s", code, out)
		}
		c.ok("Created tag %s", tag)
		fmt.Fprintf(c.out, "  Pushed to %s\n", remote)
		return 0
	}
	c.ok("Created tag %s", tag)
	fmt.Fprintf(c.out, "  Push with: %s\n", pushCmd)
	return 0
}
