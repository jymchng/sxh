# fixtures: a local marketplace with plugins at $W/mk
r() { echo "\$ $N $*"; $P "$@" </dev/null; echo "[exit $?]"; }
f() { echo "--- $1"; cat "$1" 2>&1 | sed -E 's/"(installedAt|lastUpdated|addedAt|firstStartTime)": "[^"]*"/"\1": "T"/' ; echo; }
mkfix() {
M=$W/mk
mkdir -p $M/.claude-plugin $M/plugins/alpha/.claude-plugin $M/plugins/alpha/commands/sub $M/plugins/alpha/agents $M/plugins/alpha/skills/sk1 $M/plugins/alpha/hooks $M/plugins/beta $M/plugins/broken/.claude-plugin $M/plugins/gamma/.claude-plugin
cat > $M/.claude-plugin/marketplace.json <<J
{"name":"localmk","owner":{"name":"Tester"},"metadata":{"description":"A local test marketplace","version":"1.0.0"},
 "plugins":[
  {"name":"alpha","source":"./plugins/alpha","description":"Alpha plugin","version":"1.2.3","author":{"name":"Al"},"category":"testing","keywords":["a","b"]},
  {"name":"beta","source":"./plugins/beta","description":"Beta without manifest","strict":false,"commands":["./cmds/hello.md"]},
  {"name":"broken","source":"./plugins/broken","description":"Broken manifest"},
  {"name":"gamma","source":"./plugins/gamma","description":"Gamma depends on alpha"},
  {"name":"missing","source":"./plugins/missing","description":"No folder"}
 ]}
J
cat > $M/plugins/alpha/.claude-plugin/plugin.json <<J
{"name":"alpha","version":"1.2.3","description":"Alpha plugin","author":{"name":"Al"},"homepage":"https://example.invalid/alpha","license":"MIT","keywords":["a","b"]}
J
printf -- '---\ndescription: Say hello from alpha\nargument-hint: [who]\n---\nHello $ARGUMENTS from alpha in ${CLAUDE_PLUGIN_ROOT}\n' > $M/plugins/alpha/commands/hello.md
printf -- '---\ndescription: Nested command\n---\nNested body\n' > $M/plugins/alpha/commands/sub/deep.md
printf -- '---\nname: helper\ndescription: Alpha helper agent\ntools: Read\n---\nYou are the alpha helper.\n' > $M/plugins/alpha/agents/helper.md
printf -- '---\nname: sk1\ndescription: Alpha skill one\n---\nSkill one body.\n' > $M/plugins/alpha/skills/sk1/SKILL.md
cat > $M/plugins/alpha/hooks/hooks.json <<J
{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"echo alpha-start"}]}]}}
J
cat > $M/plugins/alpha/.mcp.json <<J
{"mcpServers":{"asrv":{"command":"python3","args":["\${CLAUDE_PLUGIN_ROOT}/srv.py"]}}}
J
mkdir -p $M/plugins/beta/cmds; printf 'Beta hello\n' > $M/plugins/beta/cmds/hello.md
echo '{"name": "broken", "version": 5, bad' > $M/plugins/broken/.claude-plugin/plugin.json
cat > $M/plugins/gamma/.claude-plugin/plugin.json <<J
{"name":"gamma","version":"0.1.0","description":"Gamma","dependencies":["alpha"]}
J
}
