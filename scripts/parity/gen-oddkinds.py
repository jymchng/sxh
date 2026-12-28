#!/usr/bin/env python3
# Generates tests/parity/scenarios/oddkinds.json (OWN-122): one Bash command a variant, then a Write
# that is refused, so that the result has tool_calls: which commands count as read_only, which run
# without a rule, and the permission_decision each gets.
import json, sys
out = sys.argv[1]
W = "{{ws}}"
name = "oddkinds"
cmds = [
    ("echo", "echo one"), ("echo-default", "echo ${FOO:-unset} one"), ("ls-tmp-null", "ls /tmp >/dev/null && echo listed"),
    ("ls-tmp", "ls /tmp"), ("ls", "ls"), ("ls-null", "ls >/dev/null"), ("ls-err-null", "ls 2>/dev/null"),
    ("ls-err-out", "ls 2>&1"), ("cat", "cat notes.txt"), ("pipe", "cat notes.txt | wc -l"), ("redirect", "echo hi > out.txt"),
    ("append", "echo hi >> out.txt"), ("var-home", "echo $HOME"), ("subst", 'echo "$(date)"'), ("pwd", "pwd"), ("date", "date"),
    ("git-status", "git status"), ("exit", "exit 3"), ("echo-exit", "echo two; exit 3"), ("true", "true"), ("rm", "rm -f nothing"),
    ("cd-ls", "cd sub && ls"), ("sleep", "sleep 0.1"), ("grep", "grep alpha notes.txt"), ("find", "find . -name '*.txt'"),
    ("wc", "wc -l notes.txt"), ("head", "head -1 notes.txt"), ("two-lines", "echo a\necho b"), ("background", "echo a &"),
    ("assign", "FOO=1 echo x"), ("which", "which ls"), ("uname", "uname -a"), ("env", "env"), ("printenv", "printenv HOME"),
    ("mkdir", "mkdir d"), ("touch", "touch f"), ("sed-n", "sed -n 1p notes.txt"), ("sed-i", "sed -i s/a/b/ notes.txt"),
    ("ls-etc", "ls /etc"), ("cat-outside", "cat /etc/hostname"), ("python", "python3 -c 'print(1)'"), ("empty", ""),
    ("comment", "# nothing"), ("ls-semicolon", "ls; pwd"), ("ls-or", "ls nope || echo no"), ("test", "test -f notes.txt && echo yes"),
    ("here-string", "cat <<< hi"), ("stdin-file", "wc -l < notes.txt"), ("echo-glob", "echo *.txt"), ("echo-tilde", "echo ~"),
    # Second round: the commands of oddbash whose kind was not known.
    ("false", "false"), ("printf", "printf 'x\\n'"), ("cd-tmp", "cd /tmp && pwd"), ("cat-stdin", "cat"), ("nosuch", "nosuchcommand-xyz"),
    ("tty", "tty; test -t 0 && echo in-tty; echo end"), ("seq-pipe", "seq 1 3 | head -1"), ("yes-pipe", "yes | head -c 100 | wc -c"),
    ("ulimit", "ulimit -n; umask"), ("fn-call", "f"), ("wait", "wait; echo waited"), ("heredoc", "cat <<'EOF'\nheredoc $HOME\nEOF"),
    ("brace", "printf '%s\\n' {1..3}"), ("subshell", "true; (exit 7)"), ("unterminated", "echo 'unterminated"), ("unicode", "echo é ✓ 日本"),
    ("for-pipe", "for i in 1 2 3; do echo $i; done | tac"), ("alias-use", "ll notes.txt | wc -l"), ("tac", "tac notes.txt"),
]
def script(cmd):
    return {"rules": [
        {"name": "s00-Bash", "match": {"prompt": "parity " + name, "step": 0, "tools": True},
         "reply": {"content": [{"type": "tool_use", "name": "Bash", "input": {"command": cmd}}]}},
        {"name": "s01-Write", "match": {"prompt": "parity " + name, "step": 1, "tools": True},
         "reply": {"content": [{"type": "tool_use", "name": "Write", "input": {"file_path": W + "/new.txt", "content": "n\n"}}]}},
        {"name": "final", "match": {"prompt": "parity " + name, "tools": True}, "reply": {"content": [{"type": "text", "text": "Done."}]}}]}
V = [{"name": n, "script": script(c)} for n, c in cmds]
# The same under a rule that allows every Bash command: the kind of a call that ran.
V += [{"name": n + "-allowed", "script": script(c), "args": ["--allowedTools", "Bash"]} for n, c in cmds
      if n in ("echo-default", "ls-tmp-null", "redirect", "exit", "rm", "background", "subst", "python")]
doc = {"name": name, "description": "Bash commands one at a time, then a refused Write: which calls a result counts as read_only, which run without a rule.",
       "prompt": "parity " + name + ": go", "modes": ["stream-json"], "timeout": 60,
       "files": {"notes.txt": "alpha\n", "sub/in.txt": "x\n"}, "script": script("echo one"), "variants": V}
json.dump(doc, open(out, "w"), indent=2)
open(out, "a").write("\n")
