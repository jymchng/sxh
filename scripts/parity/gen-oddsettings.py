#!/usr/bin/env python3
# Generates tests/parity/scenarios/oddsettings.json (OWN-122): user settings with valid, invalid and odd values.
import json, sys
out = sys.argv[1]
W = "{{ws}}"
name = "oddsettings"
calls = [("Bash", {"command": "echo ${FOO:-unset} one"}), ("Read", {"file_path": W + "/notes.txt"}),
         ("Write", {"file_path": W + "/new.txt", "content": "n\n"}), ("Bash", {"command": "ls /tmp >/dev/null && echo listed"}),
         ("Edit", {"file_path": W + "/notes.txt", "old_string": "alpha", "new_string": "beta"})]
rules = []
for i, (tool, inp) in enumerate(calls):
    rules.append({"name": "s%02d-%s" % (i, tool), "match": {"prompt": "parity " + name, "step": i, "tools": True},
                  "reply": {"content": [{"type": "tool_use", "name": tool, "input": inp}]}})
rules.append({"name": "final", "match": {"prompt": "parity " + name, "tools": True}, "reply": {"content": [{"type": "text", "text": "Done."}]}})
V = []
def var(n, settings, **k): V.append(dict({"name": n, "settings": settings}, **k))
P = lambda **k: {"permissions": k}
var("empty", {})
var("env", {"env": {"FOO": "bar"}})
var("env-number", {"env": {"FOO": 1}})
var("env-list", {"env": ["FOO=bar"]})
var("env-null", {"env": None})
var("allow-bash", P(allow=["Bash"]))
var("allow-rule", P(allow=["Bash(echo *)", "Read"]))
var("allow-colon", P(allow=["Bash(echo:*)"]))
var("allow-lower", P(allow=["bash"]))
var("allow-string", P(allow="Bash"))
var("allow-badrule", P(allow=["Bash(echo", "Read"]))
var("allow-unknown-tool", P(allow=["NoSuchTool", "Bash"]))
var("allow-empty-rule", P(allow=["", "Bash"]))
var("deny-read", P(allow=["Bash", "Read"], deny=["Read"]))
var("deny-path", P(allow=["Bash", "Read", "Write", "Edit"], deny=["Read(./notes.txt)"]))
var("ask-bash", P(allow=["Bash"], ask=["Bash(echo *)"]))
var("edit-rule", P(allow=["Edit(*.txt)"]))
var("mode-accept", P(defaultMode="acceptEdits"))
var("mode-plan", P(defaultMode="plan"))
var("mode-dontask", P(defaultMode="dontAsk", allow=["Bash(echo *)"]))
var("mode-bogus", P(defaultMode="bogus"))
var("mode-number", P(defaultMode=3))
var("perm-unknown-key", P(allow=["Bash"], nope=True))
var("perm-list", {"permissions": ["Bash"]})
var("add-dirs", P(allow=["Bash"], additionalDirectories=["/tmp", "/nonexistent/x"]))
var("add-dirs-string", P(additionalDirectories="/tmp"))
var("unknown-key", {"noSuchSetting": True, "permissions": {"allow": ["Bash"]}})
var("schema-key", {"$schema": "https://json.schemastore.org/claude-code-settings.json", "permissions": {"allow": ["Bash"]}})
var("model", {"model": "claude-sonnet-5"})
var("model-unknown", {"model": "no-such-model"})
var("model-number", {"model": 5})
var("cleanup-string", {"cleanupPeriodDays": "x"})
var("cleanup-negative", {"cleanupPeriodDays": -1})
var("output-style-unknown", {"outputStyle": "nope"})
var("coauthor-false", {"includeCoAuthoredBy": False})
var("thinking-string", {"alwaysThinkingEnabled": "yes"})
var("effort-bogus", {"effortLevel": "bogus"})
var("effort-high", {"effortLevel": "high"})
var("language", {"language": "french"})
var("disable-hooks-string", {"disableAllHooks": "yes"})
var("sandbox-bad", {"sandbox": {"enabled": "x"}})
var("statusline-bad", {"statusLine": "echo x"})
var("apikeyhelper", {"apiKeyHelper": "echo sk-ant-api03-helper-key"})
var("apikeyhelper-fails", {"apiKeyHelper": "exit 3"})
var("plugins-list", {"enabledPlugins": ["a@b"]})
var("mcp-enable", {"enableAllProjectMcpServers": True, "enabledMcpjsonServers": ["x"], "disabledMcpjsonServers": "y"})
var("hooks-null", {"hooks": None})
var("flag-wins", P(deny=["Bash"]), args=["--allowedTools", "Bash"])
var("flag-settings-merge", P(allow=["Read"]), args=["--settings", json.dumps(P(allow=["Bash"]))])
var("flag-settings-deny", P(allow=["Bash"]), args=["--settings", json.dumps(P(deny=["Bash"]))])
var("sources-none", P(allow=["Bash"]), args=["--setting-sources", ""])
var("sources-project", P(allow=["Bash"]), args=["--setting-sources", "project"])
var("env-flag-settings", {"env": {"FOO": "user"}}, args=["--settings", json.dumps({"env": {"FOO": "flag"}, "permissions": {"allow": ["Bash"]}})])
s = {"name": name, "description": "User settings: valid, invalid and odd values of permissions, env, model and other keys; what is refused, warned of and applied.",
     "prompt": "parity oddsettings: go", "modes": ["json"], "timeout": 60,
     "files": {"notes.txt": "alpha\n"}, "script": {"rules": rules}, "variants": V}
json.dump(s, open(out + "/oddsettings.json", "w"), indent=2); open(out + "/oddsettings.json", "a").write("\n")
