#!/usr/bin/env python3
# Generates tests/parity/scenarios/odd*.json (OWN-122): tool calls with unusual
# input, one call per step, so that each tool result can be compared.
#   python3 scripts/parity/gen-odd.py tests/parity/scenarios
import json, sys
out = sys.argv[1]
W = "{{ws}}"
def scen(name, desc, calls, files=None, args=None, settings=None, modes=None, variants=None):
    prompt = "parity %s: go" % name
    rules = []
    # A call of three parts (tool, input, "wait") is a step added after
    # the others were numbered: it takes the name of the call before it
    # (s06-wait), so the names of the calls after it stay.
    n = 0
    for i, call in enumerate(calls):
        tool, inp = call[0], call[1]
        rname = "s%02d-%s" % (n, tool)
        if len(call) > 2:
            rname = "s%02d-%s" % (n - 1, call[2])
        else:
            n += 1
        rules.append({"name": rname, "match": {"prompt": "parity " + name, "step": i, "tools": True},
                      "reply": {"content": [{"type": "tool_use", "name": tool, "input": inp}]}})
    rules.append({"name": "final", "match": {"prompt": "parity " + name, "step": len(calls), "tools": True},
                  "reply": {"content": [{"type": "text", "text": "Done."}]}})
    s = {"name": name, "description": desc, "prompt": prompt, "modes": modes or ["stream-json"],
         "args": args or ["--allowedTools", "Bash,Read,Edit,Write,Grep,Glob,NotebookEdit,WebFetch,WebSearch,Agent,Skill,TodoWrite"], "timeout": 240, "script": {"rules": rules}}
    if files: s["files"] = files
    if settings: s["settings"] = settings
    if variants: s["variants"] = variants
    json.dump(s, open("%s/%s.json" % (out, name), "w"), indent=2); open("%s/%s.json" % (out, name), "a").write("\n")

B = lambda c, **k: ("Bash", dict(command=c, **k))
R = lambda p, **k: ("Read", dict(file_path=p if p.startswith("/") or p.startswith("{{") else W + "/" + p, **k))

setup = ("printf 'caf\\xe9 au lait\\nsecond\\n' > latin1.txt; printf '\\xef\\xbb\\xbfbom line\\nnext\\n' > bom.txt; "
         "printf 'a\\0b\\nline\\n' > nul.txt; ln -s notes.txt link.txt; ln -s /nonexistent/x dangling; ln -s sub linkdir; "
         "head -c 5000 /dev/zero | tr '\\0' x > long.txt; echo >> long.txt; printf 'no newline' > nonl.txt; "
         "printf 'secret\\n' > locked.txt; chmod 000 locked.txt; printf '\\xff\\xfeh\\0i\\0\\n\\0' > utf16.txt; "
         "printf 'tab\\there\\r\\nmixed\\nend\\r\\n' > mixed.txt; : > empty.txt; echo ok")
files = {"notes.txt": "alpha line\nsecond line\nthird line\n", "crlf.txt": "one\r\ntwo\r\nthree\r\n",
         "sub/inner.txt": "inner one\ninner two\n", "sp ace.txt": "spaced\n", "unicode-é.txt": "héllo wörld ✓\n日本語\n"}

scen("oddread", "Read on unusual files and arguments.", [
    B(setup),
    R("crlf.txt"), R("latin1.txt"), R("bom.txt"), R("nul.txt"), R("link.txt"), R("dangling"), R("linkdir"),
    R("linkdir/inner.txt"), R("long.txt"), R("nonl.txt"), R("locked.txt"), R("utf16.txt"), R("mixed.txt"),
    R("sp ace.txt"), R("unicode-é.txt"), R("/dev/zero"), R("/dev/null"), R("/proc/self/status", limit=2),
    R("notes.txt", offset=0), R("notes.txt", limit=0), R("notes.txt", offset=2, limit=1), R("notes.txt", offset=-1),
    R("notes.txt", offset="2"), R("notes.txt", offset=1.5), R("notes.txt", limit=99999999), R("notes.txt", pages="1-2"),
    R("notes.txt", offset=3), R("notes.txt", offset=4), R("notes.txt", offset=100),
    ("Read", {"file_path": "notes.txt"}), ("Read", {"file_path": "~/nothing.txt"}), ("Read", {"file_path": ""}),
    ("Read", {}), ("Read", {"file_path": W + "/notes.txt", "bogus": 1}), ("Read", {"file_path": 5}),
    ("Read", {"file_path": W + "/notes.txt", "limit": "abc"}), ("Read", {"file_path": W + "/notes.txt", "offset": None}),
    R("NOTES.TXT"), R("note.txt"), R("sub"), R("sub/"), R("notes.txt/"), R("./notes.txt"),
    ("Read", {"file_path": W + "/sub/../notes.txt"}), ("Read", {"file_path": W + "//notes.txt"}),
], files=files)

E = lambda p, o, n, **k: ("Edit", dict(file_path=W + "/" + p, old_string=o, new_string=n, **k))
Wr = lambda p, c: ("Write", dict(file_path=W + "/" + p, content=c))
scen("oddedit", "Edit and Write on unusual files and arguments.", [
    B(setup),
    R("crlf.txt"), E("crlf.txt", "two", "TWO\nextra"), B("od -c crlf.txt | head -5"),
    E("crlf.txt", "one\ntwo", "x"), E("crlf.txt", "one\r\nTWO", "uno\r\ndos"), B("od -c crlf.txt | head -5"),
    R("latin1.txt"), E("latin1.txt", "second", "deuxième"), B("od -c latin1.txt | head -5"),
    R("bom.txt"), E("bom.txt", "bom line", "BOM LINE"), B("od -c bom.txt | head -3"),
    R("utf16.txt"), E("utf16.txt", "hi", "ho"), B("od -c utf16.txt | head -3"),
    R("link.txt"), E("link.txt", "alpha", "ALPHA"), B("ls -l link.txt notes.txt | awk '{print $1, $NF}'; cat notes.txt"),
    Wr("link.txt", "rewritten through link\n"), B("ls -l link.txt notes.txt | awk '{print $1, $NF}'; cat notes.txt"),
    Wr("dangling", "x\n"), Wr("sub", "x\n"), Wr("deep/er/new.txt", "made\n"), B("cat deep/er/new.txt"),
    Wr("nonl.txt", "replaced without read"), Wr("locked.txt", "x"), E("locked.txt", "secret", "s"),
    E("notes.txt", "", "prepended"), E("brandnew.txt", "", "created by edit\n"), B("cat brandnew.txt"),
    E("empty.txt", "", "filled\n"), B("cat empty.txt"),
    E("missing.txt", "a", "b"), E("notes.txt", "ALPHA line", "ALPHA line"), E("notes.txt", "line", "LINE"),
    E("notes.txt", "line", "LINE", replace_all=True), E("notes.txt", "line", "LINE", replace_all="true"),
    E("notes.txt", "nomatch", "x"), E("sub", "a", "b"),
    R("nonl.txt"), E("nonl.txt", "replaced without read", "kept\n\n\n"), B("od -c nonl.txt | tail -3"),
    R("mixed.txt"), E("mixed.txt", "tab\there", "tab  here"), B("od -c mixed.txt | head -4"),
    Wr("crlf2.txt", "a\r\nb\r\n"), B("od -c crlf2.txt | head -2"),
    R("crlf2.txt"), Wr("crlf2.txt", "c\nd\n"), B("od -c crlf2.txt | head -2"),
    Wr("trail.txt", "x   \ny\t\n"), E("trail.txt", "x   \ny", "x\ny"), B("od -c trail.txt"),
    ("Edit", {"file_path": W + "/notes.txt", "old_string": "a"}), ("Edit", {"file_path": "notes.txt", "old_string": "third", "new_string": "3rd"}),
    ("Write", {"file_path": W + "/x.txt"}), ("Write", {"content": "x"}), ("Write", {"file_path": W + "/x.txt", "content": 5}),
    Wr("x.txt", ""), B("ls -l x.txt | awk '{print $5}'"),
    Wr("sp ace.txt", "over\n"), Wr("unicode-é.txt", "ünï\n"), B("cat 'sp ace.txt' unicode-é.txt"),
], files=files)

setup2 = ("printf 'a\\nb\\nc\\r\\nd\\n' > lfmix.txt; printf 'ro\\n' > ro.txt; chmod 444 ro.txt; printf 'caf\\xe9\\n' > latin1.txt; "
          "printf 'a\\0b\\nline\\n' > nul.txt; printf '\\xff\\xfeh\\0i\\0\\n\\0' > utf16.txt; printf '\\xef\\xbb\\xbfbom line\\nnext\\n' > bom.txt; "
          "printf '\\xfe\\xff\\0h\\0i\\0\\n' > utf16be.txt; mkdir -p rodir; printf 'x\\n' > rodir/f.txt; chmod 555 rodir; "
          "printf '#!/bin/sh\\necho hi\\n' > run.sh; chmod 755 run.sh; ln notes.txt hard.txt; echo ok")
scen("oddedit2", "Edit and Write: line endings, encodings, permissions, whitespace (second round).", [
    B(setup2),
    R("crlf.txt"), E("crlf.txt", "one\r\ntwo", "ONE\r\nTWO"), E("crlf.txt", "one\ntwo", "ONE\nTWO"), B("od -c crlf.txt | head -3"),
    E("crlf.txt", "three", "3\r\n4"), B("od -c crlf.txt | head -3"),
    R("mixed.txt"), E("mixed.txt", "mixed\nend", "MIXED\nEND"), B("od -c mixed.txt | head -3"),
    E("mixed.txt", "tab", "T\nA"), B("od -c mixed.txt | head -3"),
    R("lfmix.txt"), E("lfmix.txt", "c\nd", "C\nD"), E("lfmix.txt", "c\r\nd", "C\r\nD"), E("lfmix.txt", "a", "A\nA2"), B("od -c lfmix.txt | head -3"),
    R("notes.txt"), E("notes.txt", "alpha", "al\r\npha"), B("od -c notes.txt | head -3"),
    Wr("ws1.txt", "x   \ny\t\n"), B("od -c ws1.txt"), E("ws1.txt", "y", "z  \nw \t"), B("od -c ws1.txt"),
    Wr("ws1.md", "x   \ny\t\n"), B("od -c ws1.md"), E("ws1.md", "y", "z  \nw \t"), B("od -c ws1.md"),
    R("ro.txt"), E("ro.txt", "ro", "rw"), Wr("ro.txt", "new\n"), B("cat ro.txt; ls -l ro.txt | cut -c1-10"),
    R("rodir/f.txt"), E("rodir/f.txt", "x", "y"), Wr("rodir/f.txt", "z\n"), Wr("rodir/new.txt", "z\n"), B("cat rodir/f.txt; ls rodir"),
    R("run.sh"), E("run.sh", "hi", "ho"), B("ls -l run.sh | cut -c1-10"), Wr("run.sh", "#!/bin/sh\necho hey\n"), B("ls -l run.sh | cut -c1-10"),
    R("hard.txt"), E("hard.txt", "second", "2nd"), B("ls -l hard.txt notes.txt | awk '{print $2}'; grep -c 2nd notes.txt"),
    Wr("latin1.txt", "over\n"), R("latin1.txt"), Wr("latin1.txt", "over\n"), B("od -c latin1.txt | head -2"),
    R("nul.txt"), E("nul.txt", "line", "LINE"), Wr("nul.txt", "fresh\n"), B("od -c nul.txt | head -2"),
    R("utf16.txt"), Wr("utf16.txt", "héllo\n"), B("od -c utf16.txt | head -2"),
    R("utf16be.txt"), E("utf16be.txt", "hi", "ho"), B("od -c utf16be.txt | head -2"),
    R("bom.txt"), Wr("bom.txt", "replaced\n"), B("od -c bom.txt | head -2"),
    E("bom.txt", "replaced", "\ufeffagain"), B("od -c bom.txt | head -2"),
    Wr("new-crlf.txt", "a\r\nb\n"), B("od -c new-crlf.txt"),
    R("crlf.txt"), Wr("crlf.txt", "p\nq\n"), B("od -c crlf.txt"),
    E("notes.txt", "third line\n", ""), E("notes.txt", "second line", ""), B("od -c notes.txt | tail -4"),
    E("sub/inner.txt", "inner one\ninner two\n", ""), B("ls -l sub/inner.txt | awk '{print $5}'"),
    Wr("emoji.txt", "😀 \ud83d\n"), B("od -c emoji.txt"),
    E("notes.txt", "al", "tab\there\u2028sep"), B("od -c notes.txt | head -3"),
    Wr(".git/config", "x\n"), Wr(".claude/settings.json", "{}\n"), Wr("../outside.txt", "x\n"), Wr("/proc/self/x", "x"), Wr("/dev/null", "x"),
    ("Write", {"file_path": "rel.txt", "content": "relative\n"}), B("cat rel.txt"), ("Write", {"file_path": "~/home.txt", "content": "h\n"}), B("ls ~ | head; ls"),
    ("Write", {"file_path": W + "/a/b/../c.txt", "content": "c\n"}), B("find a"),
    Wr("x" * 300 + ".txt", "long name\n"),
    B("chmod 755 rodir; echo restored"),  # so that the next run can remove the workspace
], files=files)

scen("oddbash", "Bash on unusual commands and arguments. The step after the command that is moved to the background (sleep 3 with a timeout of 500 ms) waits 5 seconds, so that its notification does not move with the speed of the steps after it.", [
    B("echo out; echo err >&2; exit 3"), B("exit 0"), B("echo only-err >&2"), B("false"), B(""), B("   "),
    B("sleep 3", timeout=500),
    ("Bash", {"command": "sleep 5", "description": "Wait until the command of the step before, moved to the background after 500 ms, has ended: its notification then comes at one place in both programs"}, "wait"),
    B("echo hi", timeout=700000), B("echo hi", timeout=0), B("echo hi", timeout=-5), B("echo hi", timeout="1000"),
    B("kill -9 $$"), B("kill -TERM $$"), B("exit 130"), B("printf 'no newline'"), B("printf '\\n\\n\\nlead and trail\\n\\n\\n'"),
    B("printf 'a\\r\\nb\\r\\n'"), B("printf '\\033[31mred\\033[0m\\n'"), B("printf 'caf\\xe9\\n'"), B("printf 'tab\\tsep\\n'"),
    B("cd sub && pwd"), B("pwd"), B("export FOO=bar; echo set"), B("echo \"[$FOO]\""), B("cd /tmp && pwd"), B("pwd"),
    B("nosuchcommand-xyz"), B("echo $0; echo $SHELL; echo $-"), B("echo $CLAUDECODE $CLAUDE_CODE_ENTRYPOINT; echo $TERM; echo $PAGER $GIT_EDITOR"),
    B("cat"), B("read x; echo \"[$x]\""), B("tty; test -t 0 && echo in-tty; test -t 1 && echo out-tty; echo end"),
    B("echo one\necho two"), B("echo 'unterminated"), B("for i in 1 2 3; do echo $i; done | tac"), B("echo hi", description=5),
    B("echo hi", run_in_background="false"), B("echo hi", bogus=True), ("Bash", {}), ("Bash", {"command": 5}), ("Bash", {"command": ["echo", "hi"]}),
    B("seq 1 3 | head -1; echo ${PIPESTATUS[*]}"), B("yes | head -c 100000 | wc -c"), B("ulimit -n; umask"),
    B("alias ll='ls -l'; type ll"), B("ll notes.txt | wc -l"), B("f() { echo fn; }; f"), B("f"),
    B("echo $PWD; echo $OLDPWD"), B("exec 2>&1; echo merged >&2"), B("exit 1 # nothing"), B("true; (exit 7)"),
    B("sleep 0.2 & echo started"), B("wait; echo waited"), B("echo é ✓ 日本"), B("printf '%s\\n' {1..3}"), B("cat <<'EOF'\nheredoc $HOME\nEOF"),
], files={"notes.txt": "alpha\n", "sub/inner.txt": "x\n"})

G = lambda **k: ("Grep", k)
Gl = lambda **k: ("Glob", k)
sfiles = dict(files); sfiles.update({"a.go": "package a\n\nfunc Alpha() {}\n// alpha\n", "b.md": "# Alpha\nalpha beta\n", ".hidden/h.txt": "alpha hidden\n",
              "node_modules/m/x.js": "alpha mod\n", ".gitignore": "ignored.txt\n", "ignored.txt": "alpha ignored\n", "sub/deep/z.txt": "zeta alpha\n",
              "we[ird].txt": "alpha bracket\n", "UP.TXT": "ALPHA upper\n"})
# The search results are ordered by modification time: every file gets a
# fixed one, so that the order does not depend on how fast the files were
# written. Three groups share a time on purpose: Glob lists such files in
# the order their folders list them, Grep's file list by name.
stimes = [[".gitignore"], [".hidden/h.txt"], ["UP.TXT"], ["a.go"], ["b.md"], ["crlf.txt"], ["ignored.txt"], ["node_modules/m/x.js"],
          ["notes.txt", "sub/inner.txt", "sub/deep/z.txt"], ["sp ace.txt"], ["unicode-é.txt"], ["we[ird].txt"],
          ["latin1.txt", "bom.txt", "nul.txt"], ["long.txt"], ["locked.txt"], ["nonl.txt"], ["utf16.txt", "mixed.txt", "empty.txt"]]
ssetup = setup[:-len("echo ok")] + "; ".join("touch -d @%d %s" % (1767225600 + 60 * i, " ".join("'%s'" % f for f in g)) for i, g in enumerate(stimes)) + "; echo ok"
scen("oddsearch", "Grep and Glob on unusual patterns and arguments.", [
    B(ssetup),
    G(pattern="alpha"), G(pattern="("), G(pattern="alpha", path=W + "/notes.txt"), G(pattern="alpha", path=W + "/nope"), G(pattern="alpha", path="sub"),
    G(pattern="alpha", type="bogus"), G(pattern="alpha", type="go"), G(pattern="alpha", output_mode="bogus"), G(pattern="alpha", output_mode="content"),
    G(pattern="alpha", output_mode="count"), G(pattern="alpha", glob="*.{go,md}"), G(pattern="alpha", glob="!*.go"), G(pattern="alpha", glob="sub/**"),
    G(pattern=""), G(pattern="alpha", **{"-i": True}), G(pattern="alpha", **{"-i": "true", "output_mode": "content"}), G(pattern="Alpha\\(\\)", output_mode="content"),
    G(pattern="alpha\\nalpha", multiline=True, output_mode="content"), G(pattern="alpha", output_mode="content", **{"-n": False}),
    G(pattern="alpha", output_mode="content", **{"-A": 1, "-B": 1, "-C": 2}), G(pattern="alpha", output_mode="content", head_limit=2),
    G(pattern="alpha", output_mode="content", head_limit=2, offset=2), G(pattern="alpha", head_limit=0), G(pattern="alpha", head_limit=-1),
    G(pattern="alpha", offset=100), G(pattern="x{5000}", output_mode="content"), G(pattern="xxxx", output_mode="content", path=W + "/long.txt"),
    G(pattern="(?<=a)lpha", output_mode="content"), G(pattern="\\bline\\b", output_mode="content", path=W + "/crlf.txt"), G(pattern="caf", output_mode="content"),
    G(pattern="a", output_mode="content", path=W + "/nul.txt"), G(pattern="h", output_mode="content", path=W + "/utf16.txt"),
    G(pattern="secret"), G(pattern="alpha", path=W + "/link.txt", output_mode="content"), G(pattern="inner", path=W + "/linkdir"),
    G(pattern="-v"), G(pattern="--files"), G(pattern="alpha", output_mode="content", **{"-o": True}), G(pattern="[[:alpha:]]+ line", output_mode="content", path=W + "/notes.txt"),
    G(), G(pattern=5), G(pattern="alpha", bogus=1), G(pattern="alpha", path=""),
    Gl(pattern="*.txt"), Gl(pattern="**/*.txt"), Gl(pattern="*.{go,md}"), Gl(pattern="sub"), Gl(pattern="sub/*"), Gl(pattern="**"), Gl(pattern=""),
    Gl(pattern="*.txt", path=W + "/sub"), Gl(pattern="*.txt", path=W + "/notes.txt"), Gl(pattern="*.txt", path=W + "/nope"), Gl(pattern="*.txt", path="sub"),
    Gl(pattern=W + "/sub/*.txt"), Gl(pattern="we[ird].txt"), Gl(pattern="we\\[ird\\].txt"), Gl(pattern="*.TXT"), Gl(pattern="[a-b].*"), Gl(pattern="../*"),
    Gl(pattern=".*"), Gl(pattern="**/.hidden/*"), Gl(pattern="node_modules/**"), Gl(pattern="ignored.txt"), Gl(pattern="link*"), Gl(pattern="linkdir/*"),
    Gl(pattern="!*.txt"), Gl(pattern="{a,b}.*"), Gl(pattern="[", ), Gl(), Gl(pattern=5), Gl(pattern="*.txt", path=None), Gl(pattern="*.txt", path="undefined"),
], files=sfiles)

scen("oddtools", "Unknown tools, wrong argument types and the smaller tools on unusual input.", [
    ("Frobnicate", {"x": 1}), ("read", {"file_path": W + "/notes.txt"}), ("bash", {"command": "echo hi"}),
    ("TodoWrite", {"todos": [{"content": "a", "status": "bogus", "activeForm": "A"}]}), ("TodoWrite", {"todos": "x"}), ("TodoWrite", {}),
    ("TodoWrite", {"todos": []}), ("TodoWrite", {"todos": [{"content": "", "status": "pending", "activeForm": ""}]}),
    ("TodoWrite", {"todos": [{"content": "a", "status": "in_progress", "activeForm": "A"}, {"content": "b", "status": "in_progress", "activeForm": "B"}]}),
    ("TodoWrite", {"todos": [{"content": "a", "status": "completed"}]}),
    ("NotebookEdit", {"notebook_path": W + "/notes.txt", "new_source": "x"}), ("NotebookEdit", {"notebook_path": W + "/nb.ipynb", "new_source": "x"}),
    R("nb.ipynb"), ("NotebookEdit", {"notebook_path": W + "/nb.ipynb", "new_source": "x", "cell_id": "nope"}),
    ("NotebookEdit", {"notebook_path": W + "/nb.ipynb", "new_source": "print(2)", "cell_id": "c1", "edit_mode": "bogus"}),
    ("NotebookEdit", {"notebook_path": W + "/nb.ipynb", "new_source": "print(2)", "cell_id": "cell-0"}),
    ("NotebookEdit", {"notebook_path": W + "/nb.ipynb", "new_source": "print(2)", "cell_id": "c1"}), B("cat nb.ipynb"),
    ("NotebookEdit", {"notebook_path": W + "/nb.ipynb", "new_source": "# md", "edit_mode": "insert", "cell_type": "markdown"}),
    ("NotebookEdit", {"notebook_path": W + "/nb.ipynb", "new_source": "", "cell_id": "c1", "edit_mode": "delete"}), B("cat nb.ipynb"),
    R("bad.ipynb"), ("NotebookEdit", {"notebook_path": W + "/bad.ipynb", "new_source": "x", "cell_id": "c1"}),
    R("empty.ipynb"), R("nocells.ipynb"),
    ("WebFetch", {"url": "not a url", "prompt": "x"}), ("WebFetch", {"url": "ftp://example.com/x", "prompt": "x"}), ("WebFetch", {"url": "http://127.0.0.1:9/x", "prompt": "x"}),
    ("WebFetch", {"url": "https://example.com"}), ("WebFetch", {"prompt": "x"}), ("WebFetch", {"url": "file:///etc/hostname", "prompt": "x"}),
    ("WebSearch", {"query": ""}), ("WebSearch", {"query": "a"}), ("WebSearch", {}),
    ("Agent", {"prompt": "x"}), ("Agent", {"description": "d", "prompt": "x", "subagent_type": "nope"}), ("Agent", {"description": "d"}),
    ("TaskStop", {"task_id": "nope"}), ("TaskStop", {}), ("TaskOutput", {"task_id": "nope"}), ("KillShell", {"shell_id": "x"}), ("BashOutput", {"bash_id": "x"}),
    ("Skill", {"skill": "nope"}), ("Skill", {}), ("ToolSearch", {"query": ""}), ("ToolSearch", {"query": "select:Nope"}), ("ToolSearch", {}),
    ("ExitPlanMode", {"plan": "p"}), ("EnterPlanMode", {}), ("AskUserQuestion", {"questions": []}), ("AskUserQuestion", {}),
    ("SendMessage", {"to": "nobody", "message": "hi"}), ("SendMessage", {}), ("LS", {"path": W}), ("MultiEdit", {"file_path": W + "/notes.txt", "edits": []}),
], files={"notes.txt": "alpha\n", "nb.ipynb": json.dumps({"cells": [{"cell_type": "code", "id": "c1", "metadata": {}, "source": ["print(1)"], "outputs": [], "execution_count": 1}], "metadata": {}, "nbformat": 4, "nbformat_minor": 5}),
    "bad.ipynb": "{not json", "empty.ipynb": "", "nocells.ipynb": "{\"metadata\":{},\"nbformat\":4,\"nbformat_minor\":5}"})

# The `&` rule: which commands with a background job an allow rule `Bash` still asks for.
scen("oddbg", "Bash with background jobs under the allow rule Bash.", [
    B("sleep 0.2 & echo started"), B("echo a & echo b"), B("echo a &"), B("sleep 0.1 &"), B("echo a & wait"), B("sleep 0.1 & wait $!"),
    B("echo a; echo b"), B("echo a && echo b &"), B("(sleep 0.1 &)"), B("{ sleep 0.1 & }"), B("echo a &> /dev/null"), B("echo a 2>&1"),
    B("echo 'a & b'"), B("echo a \\& b"), B("true & true & true"), B("nohup sleep 0.1 &"), B("sleep 0.1 & disown"),
    B("sleep 0.1 >/dev/null 2>&1 &"), B("echo a |& cat"), B("sleep 0.1 & echo $!"), B("bash -c 'sleep 0.1 &'"),
    B("sleep 0.1 &\necho next"), B("echo a & echo b", run_in_background=True), B("if true; then sleep 0.1 & fi"),
    B("for i in 1 2; do echo $i & done; wait"), B("echo $(sleep 0.1 & echo x)"), B("sleep 0.1 & jobs"), B("sleep 0.1 & kill %1"),
    B("cat notes.txt & cat notes.txt"), B("ls & pwd"), B("echo a & echo b & wait"), B("sleep 0.1 & sleep 0.1; echo end"),
], files={"notes.txt": "alpha\n"}, args=["--allowedTools", "Bash"])
scen("oddbg2", "Bash with background jobs: default mode, a rule Bash(*), and rules for each part.", [
    B("sleep 0.2 & echo started"), B("echo a & echo b"), B("echo a &"), B("ls & pwd"),
], args=["--allowedTools", "Bash(*)"])
scen("oddbg3", "Bash with background jobs under rules for each part.", [
    B("sleep 0.2 & echo started"), B("echo a & echo b"), B("echo a &"), B("ls & pwd"), B("echo a; echo b"),
], args=["--allowedTools", "Bash(sleep *),Bash(echo *)"])
scen("oddbg4", "Bash with background jobs with no rule (read-only commands).", [
    B("ls & pwd"), B("cat notes.txt & cat notes.txt"), B("ls &"), B("ls; pwd"), B("echo a & echo b"),
], files={"notes.txt": "alpha\n"}, args=["--permission-mode", "default"])
scen("oddbg5", "Bash with background jobs: which words lift the question.", [
    B("setsid sleep 0.1 &"), B("sleep 0.1 & echo done; wait"), B("sleep 0.1 & fg"), B("sleep 0.1 & bg"), B("timeout 1 sleep 0.1 &"),
    B("env sleep 0.1 &"), B("sleep 0.1 & echo \"$!\""), B("sleep 0.1 & pid=$!"), B("echo wait & echo b"), B("sleep 0.1 & true; kill $!"),
    B("nohup echo a & echo b"), B("echo a & nohup echo b"), B("time sleep 0.1 &"), B("command sleep 0.1 &"), B("FOO=1 sleep 0.1 &"),
    B("echo a | cat &"), B("(sleep 0.1) &"), B("{ sleep 0.1; } &"), B("sleep 0.1 & exit"), B("sleep 0.1 & sleep 0.1 & wait -n"),
    B("echo a & echo disown"), B("sleep 0.1 & echo b; disown"), B("sleep 0.1 & echo b; jobs"), B("echo a & echo b &"), B("echo a & echo b & echo c; wait"),
    B("nohup sleep 0.1 > /dev/null 2>&1 &"), B("nohup sleep 0.1 & echo started"), B("sleep 0.1 & echo started; wait $!; echo over"),
    B("wait; sleep 0.1 &"), B("echo $! ; sleep 0.1 &"), B("sleep 0.1 &\nwait"), B("sleep 0.1 & # wait"), B("sleep 0.1 & echo 'wait'"),
    B("true && sleep 0.1 & wait"), B("sleep 0.1 & sleep 0.1 & wait $!"), B("sleep 0.1 & disown; sleep 0.1 &"), B("kill -0 $$ & echo x"),
    B("while false; do :; done & echo x"), B("f() { sleep 0.1; }; f &"), B("sleep 0.1 & wait || true"),
], args=["--allowedTools", "Bash"])
scen("oddbg6", "Bash with background jobs under a rule naming the whole command, and in acceptEdits mode.", [
    B("sleep 0.2 & echo started"), B("echo a &"),
], args=["--allowedTools", "Bash(sleep 0.2 & echo started),Bash(echo a &)", "--permission-mode", "acceptEdits"])
scen("oddbg7", "Bash with background jobs: which commands and words the question covers.", [
    B("git status &"), B("make -n &"), B("python3 -c 1 &"), B("./run.sh &"), B("nosuchcmd-xyz &"), B("sleep 0.1 & echo $HOME"),
    B("sleep 0.1 & echo ~"), B("sleep 0.1 & echo *"), B("echo \"a b\" &"), B("echo a > f.txt &"), B("nice sleep 0.1 &"),
    B("cd /tmp & ls"), B("export A=1 &"), B("A=1 &"), B("sleep 0.1 & A=1 echo x"), B(": &"), B("[ 1 ] &"), B("test 1 &"),
    B("printf x &"), B("eval ls &"), B("sh -c ls &"), B("stdbuf -o0 ls &"), B("sleep 0.1 & echo a; exit 0"), B("echo a & echo $(date +%Y)"),
    B("echo a & echo `date +%Y`"), B("echo a & echo ${X}"), B("echo a & echo $X"), B("echo a & echo $?"), B("echo a & echo $$"),
    B("echo a & true"), B("true &"), B("sleep 0.1 & wait & echo x"), B("echo wait &"), B("xargs echo < /dev/null &"), B("sleep 0.1 & echo x; echo y; wait"),
    B("unset A &"), B("set -e; sleep 0.1 &"), B("sleep 0.1 & trap '' INT"), B("sleep 0.1 & read -t 0 x"), B("sleep 0.1 & echo a | wc -l"),
    B("sleep 0.1 & echo \"$HOME\""), B("sleep 0.1 & echo '$!'"), B("sleep 0.1 & echo \\$!"), B("sleep 0.1 & exec true"), B("sleep 0.1 & source /dev/null"),
], files={"run.sh": "#!/bin/sh\necho hi\n"}, args=["--allowedTools", "Bash"])

# Removals that cannot be checked and commands the shell cannot read to
# their end (OWN-122). Every target is a name inside the run's own
# workspace that does not exist: a command that ran by mistake removes
# nothing.
scen("oddguard", "Bash: rm whose target is a command substitution, commands that end inside $( ${ $(( or a quote, a backtick or a backslash, beside the ordinary removals that run; find with an action that runs commands or deletes, substitutions in a path or a redirection, and xargs. Variants: with an allow rule for Bash, without one, without one in acceptEdits, with one in dontAsk, with rules on the commands only (rm, echo, cat, find). `ls sub` stands between the groups so that no variant has twenty refusals in a row.", [
    # rm with a recursive option on a substitution: asks whatever the rules
    B("rm -rf sub2 $(echo x)"), B("rm -rf `echo x`"), B("rm -r \"$(echo x)\""), B("command rm -rf $(echo x)"),
    B("bash -c 'rm -rf $(echo x)'"), B("cd sub && rm -rf $(echo x)"), B("rm -rf ${X:-$(echo x)}"),
    B("ls sub"),
    # ordinary removals
    B("rm -rf build"), B("rm \"$f\""), B("rm $(echo x)"), B("rm -f $(echo x)"), B("rm -rf \"sub2/$(echo x)\""),
    B("rmdir $(echo x)"), B("find . -name '*.nosuch' -delete"),
    B("ls sub"),
    # the line ends inside a substitution
    B("echo $(date"), B("echo ${X"), B("echo $((1+"), B("rm -rf sub $(date"), B("echo ok; rm -rf sub \"$(date"),
    # the line ends inside a quote or a backtick, or with a backslash
    B("echo \"unterminated"), B("echo `date"), B("echo hi \\"), B("cat notes.txt \\"), B("echo hi \\\\"),
    B("ls sub"),
    # find that runs commands; substitutions in other places; xargs
    B("find . -name '*.nosuch' -exec cat {} \\;"), B("find . -name '*.nosuch'"), B("echo $(echo sub)"), B("rm sub2/$(echo x)"),
    B("mkdir \"nosuchdir/$(echo x)\""), B("echo x > \"nosuchdir/$(echo x)\""), B("ls | xargs -I{} echo {}"), B("ls | xargs -I {} echo {}"),
    B("echo y | xargs echo"),
    # the line ends inside a single quote: Claude Code runs it, sxh asks (the last step, so that nothing after it moves)
    B("echo 'x"),
], files={"notes.txt": "alpha\n", "sub/inner.txt": "x\n"}, args=["--allowedTools", "Read"], variants=[
    # A variant's arguments come after the scenario's.
    {"name": "allowed", "args": ["--allowedTools", "Bash"]},
    {"name": "norule"},
    {"name": "accept-norule", "args": ["--permission-mode", "acceptEdits"]},
    {"name": "dontask", "args": ["--allowedTools", "Bash", "--permission-mode", "dontAsk"]},
    {"name": "prefix", "args": ["--allowedTools", "Bash(rm:*),Bash(echo:*),Bash(cat:*),Bash(find:*)"]},
])

scen("oddbash2", "Bash result fields: which commands no output is expected from, and what an exit code of 1 means.", [
    B("printf 'a\\n' > a.txt; printf 'b\\n' > b.txt; mkdir -p d1 sub2; echo ok"),
    B("mv a.txt a2.txt"), B("cp a2.txt a.txt"), B("mkdir d2"), B("rmdir d2"), B("chmod 644 a.txt"), B("touch t.txt"), B("ln -s a.txt l.txt"),
    B("cd ."), B("export A=1"), B("unset A"), B("wait"), B("true"), B(":"), B("sleep 0"), B("rm t.txt && touch t.txt"),
    B("rm t.txt; echo x"), B("echo x > f.txt"), B("mkdir -p d1 || true"), B("mkdir -p d1 || echo failed"), B("touch t.txt | cat"),
    B("FOO=1 touch t.txt"), B("touch t.txt 2>/dev/null"), B("touch t.txt > log.txt"), B("touch t.txt >> log.txt"), B("rm -f t.txt &"),
    B("umask 022"), B("cat /dev/null"), B("printf ''"), B("  touch t.txt  "), B("touch t.txt;"), B("touch t.txt\nrm t.txt"),
    B("/bin/touch t.txt"), B("git init -q g"), B("chown $(id -u) a.txt"), B("chgrp $(id -g) a.txt"), B("mkdir d3 && cd ."),
    B("touch t.txt || ls"), B("ls > /dev/null"), B("touch 'a b.txt'"), B("touch t.txt # note"), B("(touch t.txt)"),
    B("grep zzz notes.txt"), B("grep -c zzz notes.txt"), B("diff a.txt b.txt"), B("test -f nope"), B("[ -f nope ]"),
    B("cmp -s a.txt b.txt"), B("grep zzz notes.txt | cat"), B("cat notes.txt | grep zzz"),
    B("echo a; grep zzz notes.txt"), B("grep zzz notes.txt; true"), B("grep zzz notes.txt || echo no"),
    B("diff a.txt b.txt; grep zzz notes.txt"), B("false"), B("grep alpha notes.txt"), B("diff a.txt a.txt"), B("test -f a.txt"),
    B("grep zzz notes.txt && echo yes"), B("diff -q a.txt b.txt"), B("ls nope-parity"), B("git diff --no-index a.txt b.txt"),
    B("egrep zzz notes.txt"), B("FOO=1 grep zzz notes.txt"), B("cd . && grep zzz notes.txt"), B("timeout 5 grep zzz notes.txt"),
    B("[[ -f nope ]]"), B("test 1 -eq 2 && echo y"),
    B("echo hi", dangerouslyDisableSandbox=True), B("echo hi", dangerouslyDisableSandbox=False), B("touch t.txt", description="Touch"),
    B("cmp a.txt b.txt"), B("git grep zzz"), B("command grep zzz notes.txt"), B("grep zzz notes.txt 2>&1"), B("grep -q zzz notes.txt"),
], files={"notes.txt": "alpha\n"}, args=["--allowedTools", "Bash"])
scen("oddread2", "Read on files over the limits: which refusal the result's meta names.", [
    B("seq 1 60000 > huge.txt; head -c 300000 /dev/zero | tr '\\0' x > oneline.txt; seq 1 30000 > many.txt; wc -c huge.txt oneline.txt many.txt"),
    R("huge.txt"), R("huge.txt", offset=1, limit=20000), R("huge.txt", offset=10, limit=5), R("oneline.txt"), R("oneline.txt", limit=1),
    R("many.txt", offset=2), R("many.txt", limit=30000), R("many.txt"), R("many.txt", offset=20000),
], args=["--allowedTools", "Bash,Read"])

# oddprompt: the prompt screens of the commands that ask whatever rule
# names them. One command a variant; the prompt is captured and refused.
def prompts(name, desc, cmds):
    rules, variants = [], []
    for v, c in cmds:
        p = "parity %s %s:" % (name, v)
        rules.append({"name": v + "-call", "match": {"prompt": p, "step": 0, "tools": True},
                      "reply": {"content": [{"type": "tool_use", "name": "Bash", "input": {"command": c}}]}})
        rules.append({"name": v + "-final", "match": {"prompt": p, "step": 1, "tools": True},
                      "reply": {"content": [{"type": "text", "text": "All done here."}]}})
        variants.append({"name": v, "prompt": p + " go"})
    s = {"name": name, "description": desc, "prompt": variants[0]["prompt"], "modes": ["tui"],
         "args": ["--permission-mode", "manual"], "timeout": 150,
         "files": {"notes.txt": "alpha\n", "sub/inner.txt": "x\n"},
         "tui": [{"preset": "start"}, {"preset": "ask"}, {"wait": "Do you want to proceed", "timeout": 60},
                 {"settle": 1500}, {"capture": "permission"}, {"key": "Escape"},
                 {"settle": 2500, "timeout": 20}, {"capture": "refused"}],
         "script": {"rules": rules}, "variants": variants}
    json.dump(s, open("%s/%s.json" % (out, name), "w"), indent=2); open("%s/%s.json" % (out, name), "a").write("\n")

prompts("oddprompt", "The permission prompt of Bash commands that ask whatever rule names them: a command that cannot be parsed (an open quote, a backslash at the end), a find that deletes, a removal whose target is a command substitution, and commands that end inside $(. Each prompt is captured and refused with Esc.", [
    ("default", 'echo "unterminated'),
    ("backslash", "echo hi \\"),
    ("find", "find . -name '*.nosuch' -delete"),
    ("subst", "rm -rf $(echo x)"),
    ("unread", "echo $(date"),
    ("unreadrm", "rm -rf sub $(date"),
])

# allow_large lifts the limits to the room of the response: 70% of what
# is left before the conversation is compacted, measured from the usage
# of the response before and the results since. A file within the room
# comes whole; the next one, with that result in the context, as its
# first page ("allow_large had room for N tokens this turn"); a range
# over the room is refused with the room as the limit; the size limit is
# 9 bytes a token of room. The reads that print the room follow results
# without a path in them, so both programs count the same context, and
# the results together stay under the size at which a summary is
# prepared in the background.
AL = dict(allow_large=True)
scen("oddread3", "Read with allow_large: what the room of the response lifts, and what it does not.", [
    B("seq 1 30000 > many.txt; seq 1 60000 > huge.txt; seq 1 500000 > big.txt; wc -c many.txt huge.txt big.txt"),
    R("many.txt", **AL), R("huge.txt", **AL), B("echo room"), R("big.txt", offset=1, limit=90000, **AL), R("big.txt", **AL),
    R("big.txt", offset=1, limit=499999, **AL), R("huge.txt", offset=1, limit=5000, **AL), R("huge.txt", offset=1, limit=40000), R("huge.txt"),
], args=["--allowedTools", "Bash,Read"])

# oddrefuse: the words of a refusal for want of a prompt, by where the
# session runs and whether the user's setting is on.
def refusals():
    DIPSET = ["--settings", '{"permissions":{"denyInsteadOfPrompting":true}}']
    calls=[("Bash",{"command":"rm -rf build0"}),("Write",{"file_path":W+"/w.txt","content":"x\n"}),("Edit",{"file_path":W+"/notes.txt","old_string":"alpha","new_string":"beta"}),("Bash",{"command":"mkdir d1"}),("WebFetch",{"url":"https://example.com/","prompt":"title"})]
    def seq(tag,cs,final="Done."):
        r=[{"name":"%s%02d"%(tag,i),"match":{"prompt":tag,"step":i,"tools":True},"reply":{"content":[{"type":"tool_use","name":t,"input":inp}]}} for i,(t,inp) in enumerate(cs)]
        r.append({"name":tag+"-final","match":{"prompt":tag,"step":len(cs),"tools":True},"reply":{"content":[{"type":"text","text":final}]}})
        return r
    rules=[{"name":"idle","match":{"last":"idle_notification","tools":True},"reply":{"content":[{"type":"text","text":"Lead saw the teammate go idle."}]}},
           {"name":"notice","match":{"last":"<task-notification>","tools":True},"reply":{"content":[{"type":"text","text":"Lead saw the agent finish."}]}}]
    rules+=seq("paritychild",calls,"Child report.")+seq("paritymate",calls,"Mate report.")+seq("parity oddrefuse main",calls,"Main finished.")
    # The agent's and the teammate's first answer is held 2.5 s, so that
    # the lead's turn ends first in both programs, on a slow machine too:
    # both write an agent's lines as they happen, and with answers that
    # come at once their place among the lead's lines would be a race.
    for r in rules:
        if r["name"] in ("paritychild00","paritymate00"): r["reply"]["delay_ms"]=2500
    rules+=seq("parity oddrefuse sub",[("Agent",{"description":"Do it","prompt":"paritychild: do the list","subagent_type":"general-purpose"})],"Sub finished.")
    rules+=seq("parity oddrefuse mate",[("Agent",{"description":"Do it","prompt":"paritymate: do the list","name":"mate"})],"Mate started.")
    def sdk(p):
        return [{"answer":"can_use_tool","response":{"behavior":"allow","updatedInput":"{{input}}"}},{"send":{"type":"control_request","request_id":"init","request":{"subtype":"initialize"}}},{"wait":'"request_id":"init"'},
                {"send":{"type":"user","message":{"role":"user","content":p},"parent_tool_use_id":None,"session_id":"","uuid":"11111111-1111-4111-8111-111111111111"}},{"wait":'"type":"result"',"timeout":120},{"sleep":4000},{"close":True}]
    def tui(w): return [{"preset":"start"},{"preset":"ask"},{"wait":w,"timeout":100},{"since":17},{"settle":3000,"timeout":20},{"capture":"end"}]
    TE={"CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS":"1"}
    V=[]
    for kind,p,w in (("main","parity oddrefuse main: go","Main finished"),("sub","parity oddrefuse sub: go","Sub finished"),("mate","parity oddrefuse mate: go","Lead saw the teammate go idle|Lead saw the agent finish")):
        env=TE if kind=="mate" else None
        def add(n,**k):
            v={"name":kind+"-"+n,"prompt":p}; v.update(k)
            if env: v["env"]=env
            V.append(v)
        add("pp",modes=["stream-json"])
        add("ppset",modes=["stream-json"],args=DIPSET)
        add("sdkset",modes=["sdk"],args=["--permission-prompt-tool","stdio"]+DIPSET,sdk=sdk(p))
        add("tuiset",modes=["tui"],args=["--permission-mode","manual"]+DIPSET,tui=tui(w))
    s={"name":"oddrefuse","description":"What the model is told about a call refused for want of a prompt: print mode, print mode with permissions.denyInsteadOfPrompting, SDK mode and a terminal session with the setting; in the main conversation, in a subagent and in a teammate.","prompt":"parity oddrefuse main: go","modes":["stream-json"],"args":["--allowedTools","Read"],"timeout":200,"files":{"notes.txt":"alpha\n"},"script":{"rules":rules},"variants":V}

    json.dump(s, open("%s/%s.json" % (out, "oddrefuse"), "w"), indent=2); open("%s/%s.json" % (out, "oddrefuse"), "a").write("\n")

refusals()

# oddnorun: the transcript rows of calls refused before they ran.
def norun():
    RD = ("Read", {"file_path": W + "/notes.txt"})
    WR = ("Write", {"file_path": W + "/w.txt", "content": "x\n"})
    ED = ("Edit", {"file_path": W + "/notes.txt", "old_string": "alpha", "new_string": "beta"})
    DIP={"permissions":{"denyInsteadOfPrompting":True}}
    HOOK={"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"echo '{\"hookSpecificOutput\":{\"hookEventName\":\"PreToolUse\",\"permissionDecision\":\"deny\",\"permissionDecisionReason\":\"no shell here\"}}'"}]}]}}
    variants=[
     ("one",   [[B("rm -rf build0")]], DIP, None),
     ("three", [[B("rm -rf build0")],[B("rm -rf build1")],[B("rm -rf build2")]], DIP, None),
     ("mixed", [[B("ls sub")],[B("rm -rf build0")],[RD],[WR],[B("rm -rf build1")],[B("ls sub")]], DIP, None),
     ("batch", [[B("rm -rf build0"),B("rm -rf build1"),B("rm -rf build2")]], DIP, None),
     ("batchmixed", [[B("ls sub"),B("rm -rf build1"),RD,WR]], DIP, None),
     ("files", [[WR],[ED]], DIP, None),
     ("kinds", [[B("mkdir d1")],[("WebFetch",{"url":"https://example.com/","prompt":"title"})],[B("rm -rf build0")]], DIP, None),
     ("rule",  [[B("rm -rf build0")],[B("rm -rf build1")],[B("ls sub")]], {"permissions":{"deny":["Bash(rm:*)"]}}, None),
     ("hook",  [[B("rm -rf build0")],[B("rm -rf build1")],[RD]], HOOK, None),
     ("dontask",[[B("rm -rf build0")],[B("rm -rf build1")],[WR]], None, ["--permission-mode","dontAsk"]),
     ("userno",[[B("rm -rf build0")]], None, None),
     ("usernobatch",[[B("rm -rf build0"),B("rm -rf build1")]], None, None),
    ]
    rules=[];V=[]
    for name,steps,settings,args in variants:
        p="parity oddnorun %s:"%name
        for i,calls in enumerate(steps):
            rules.append({"name":"%s-%02d"%(name,i),"match":{"prompt":p,"step":i,"tools":True},"reply":{"content":[{"type":"tool_use","name":t,"input":inp} for t,inp in calls]}})
        rules.append({"name":name+"-final","match":{"prompt":p,"step":len(steps),"tools":True},"reply":{"content":[{"type":"text","text":"All done here."}]}})
        v={"name":name,"prompt":p+" go"}
        if settings: v["settings"]=settings
        v["args"]=args or ["--permission-mode","manual"]
        if name.startswith("userno"):
            v["tui"]=[{"preset":"start"},{"preset":"ask"},{"wait":"Do you want to proceed","timeout":60},{"settle":1500},{"key":"Escape"},{"since":17},{"settle":3000,"timeout":20},{"capture":"end"}]
        V.append(v)
    s={"name":"oddnorun","description":"The transcript rows of calls that were refused: one, several, in one reply, mixed with calls that ran; refused by permissions.denyInsteadOfPrompting, a deny rule, a PreToolUse hook, dontAsk mode and the user (Esc at the prompt).","prompt":V[0]["prompt"],"modes":["tui"],"timeout":150,
       "files":{"notes.txt":"alpha\n","sub/inner.txt":"x\n"},
       "tui":[{"preset":"start"},{"preset":"ask"},{"wait":"All done here","timeout":80},{"since":17},{"settle":3000,"timeout":20},{"capture":"end"}],
       "script":{"rules":rules},"variants":V}

    json.dump(s, open("%s/%s.json" % (out, "oddnorun"), "w"), indent=2); open("%s/%s.json" % (out, "oddnorun"), "a").write("\n")

norun()
