#!/usr/bin/env python3
"""Odd terminal screens (OWN-139): unusual answers, tool results, prompts
and dialogs, each a step of a scripted session whose screen is captured.

    gen-oddscreen.py <folder>     # writes the scenario files there
"""
import json, sys, os

W = "{{ws}}"
out = sys.argv[1]
os.makedirs(out, exist_ok=True)


def text(s): return {"content": [{"type": "text", "text": s}]}
def call(name, **i): return {"content": [{"type": "tool_use", "name": name, "input": i}]}
def calls(*cs): return {"content": [{"type": "tool_use", "name": n, "input": i} for n, i in cs]}


class S:
    """One session: replies in the order of the assistant's messages."""
    def __init__(s, size="120x50", bylast=False):
        # bylast: the reply goes by the prompt, and every other request
        # (a call that was answered) gets "ok.".
        s.bylast, s.names = bylast, []
        s.replies, s.tui, s.n = [], [{"preset": "start"}, {"size": size}, {"settle": 800}], 0
        s.tui.append({"since": 12})

    def ask(s, name, *replies, prompt=None, keys=(), settle=1500, ctrlo=False, colours=False):
        s.n += 1
        s.replies += replies
        s.names.append(name)
        s.tui += [{"type": prompt or f"case {name}" + ("!" if s.bylast else "")}, {"key": "Enter"}, {"settle": settle, "timeout": 25}]
        s.cap(name, colours)
        for k in keys:
            s.key(k, f"{name}-{k}", colours)
        if ctrlo:
            s.key("C-o", name + "-ctrlo", colours); s.key("C-o")
        return s

    def cap(s, name, colours=False):
        s.tui.append({"capture": name, **({"colours": True} if colours else {})})

    def key(s, k, name=None, colours=False, settle=700):
        s.tui += [{"key": k}, {"settle": settle, "timeout": 10}]
        if name: s.cap(name, colours)
        return s

    def script(s):
        if s.bylast:
            rs = [{"name": n, "match": {"last": f"case {n}!", "tools": True}, "reply": r} for n, r in zip(s.names, s.replies)]
            return {"rules": rs + [{"name": "ok", "match": {"tools": True}, "reply": text("ok.")}]}
        return {"rules": [{"name": f"r{i}", "match": {"prompt": "", "step": i, "tools": True}, "reply": r}
                          for i, r in enumerate(s.replies)]}


def write(name, desc, sessions, files=None, args=(), settings=None):
    vs = [{"name": k, "script": v.script(), "tui": v.tui} for k, v in sessions.items()]
    json.dump({"name": name, "description": desc, "prompt": "go", "modes": ["tui"], "ci": False,
               "files": files or {}, "args": list(args), **({"settings": settings} if settings else {}),
               "script": {"rules": []}, "tui": [{"preset": "start"}], "variants": vs, "timeout": 400},
              open(os.path.join(out, name + ".json"), "w"), indent=1, ensure_ascii=False)


F = "```"
MD = {
 "lists": "Intro:\n- one\n  - two\n    - three\n      - four\n- a\n\n  para in item\n\n  " + F + "go\n  x := 1\n  " + F + "\n- b\n1. x\n2. y\n   - in y\n   1. num in y\n* star\n+ plus",
 "ordered": "5. five\n6. six\n\ntext\n\n0. zero\n1. one\n\n98) a\n99) b\n100) c\n\n1. loose\n\n2. loose two\n\n3. loose three\n   continued line\n   and more",
 "table": "| Left | Mid | Right |\n|:--|:-:|--:|\n| 日本語 | 🎉 ok | 1 |\n| `a|b` | x \\| y | 22222 |\n| | **bold** | [l](http://e.com) |\n| short |\n| a | b | c | d |\nright after",
 "table2": "| only head |\n|---|\n\n| a | b |\n|---|---|\n| one<br>two | &amp; &lt; |\n\nno pipe | table\n--- | ---\n1 | 2",
 "heads": "# H1 `code`\n## H2 **b**\n### H3\n#### H4\n##### H5\n###### H6\n####### H7\n#nohead\n# Closed #\nSetext one\n===\nSetext two\n---\nafter\n\n---\n***\n___\nend",
 "html": "a <b>bold</b> c<br>d\n\n<details><summary>Sum</summary>\n\ninner\n\n</details>\n\n<!-- gone? -->\n\n&copy; &amp; &lt;tag&gt; &nbsp;| &#39;\n\n<thinking>t</thinking>\n\nend",
 "tasks": "- [ ] todo\n- [x] done\n- [X] Done\n  - [ ] sub\n\nfoot[^1]\n\n[^1]: The note.\n\nterm\n: def",
 "links": "[t](http://e.com/a \"title\") <http://auto.com> <me@x.org> http://bare.com/x_y_z. [ref][r] [http://same.com](http://same.com) ![alt](http://i.com/i.png) [rel](./a.go) [f](/etc/hosts) [](http://empty.com) www.w.com\n\n[r]: http://ref.com\n",
 "inline": "**b**text ***both*** **un closed *it* _u_ __d__ snake_case_x a*b*c 2*3*4 ~~del~~ ~one~ `` a`b `` ` x ` \\*esc\\* \\\\ \\_ **`cb`** *a **b** c* ==hl== H~2~O x^2^ :smile:",
 "quotes": "> q1\n> > q2\n> > > q3\n>\n> - li\n>   - li2\n>\n> " + F + "py\n> def f(): pass\n> " + F + "\n> lazy\ncontinued\n\n> # head\n> | a | b |\n> |---|---|\n> | 1 | 2 |",
 "code": F + "\nno lang\n\ttab\n" + F + "\n~~~sh\necho hi # c\n~~~\n    indented code\n\n" + F + "diff\n- old\n+ new\n@@ x @@\n" + F + "\n" + F + F[:0] + "\n" + F + "\n````md\n" + F + "js\nlet a\n" + F + "\n````",
 "unclosed": "Start\n" + F + "python\nfor i in range(3):\n    print(i)",
 "breaks": "two spaces  \nnext\\\nback\nsoft\n\n\n\n\nfar\n\n   three lead\n\ttabbed\n\ntrail   ",
 "long": "w" * 300 + "\n\n" + "日本" * 90 + "\n\n- " + "x" * 200 + "\n- " + "word " * 60,
 "ctl": "esc \x1b[31mred\x1b[0m cr a\rb bel \x07 bs a\x08b zw a\u200bb rtl \u05e9\u05dc\u05d5\u05dd nbsp a\u00a0b comb e\u0301 fam 👨‍👩‍👧 flag 🇩🇪 kc 1️⃣ end",
 "math": "$x^2 + y_1$ and $$\\int_0^1 f$$ and \\(a\\) \\[b\\]\n\n$$\nE = mc^2\n$$\n\n" + F + "mermaid\ngraph TD; A-->B\n" + F,
 "listcode": "1. Do:\n" + F + "sh\nls\n" + F + "\n2. Then\n\n   | a | b |\n   |---|---|\n   | 1 | 2 |\n\n   > quote in item\n\n3. ### head in item",
 "ws": "\n\n  lead blank",
 "one": ".",
 "yaml": "---\nname: x\n---\n\nbody\n\n1986\\. A year\n1986. A year\n\n- \n- after empty\n-nospace\n1.nospace",
}
sess = {}
for size in ("120x50", "60x40"):
    keys = list(MD)
    for part in range(3):
        s = S(size)
        for k in keys[part::3]:
            s.ask(k, text(MD[k]), colours=(size == "120x50"))
        sess[f"md{part}-{size[:-3]}"] = s
write("scrmd", "Unusual Markdown in answers.", sess)

B = lambda c, **k: call("Bash", command=c, **k)
ok = text("ok.")
tools = S()
for n, c in {
    "ansi": "printf '\\033[31mred\\033[0m \\033[1mbold\\033[0m plain\\n\\033[38;5;200mpink\\033[0m\\n'",
    "progress": "printf '10%%\\r50%%\\r100%%\\ndone\\n'",
    "longline": "python3 -c \"print('z'*500)\"",
    "json": "echo '{\"a\":1,\"b\":[1,2,{\"c\":null}],\"u\":\"\\u00e9\"}'",
    "many": "seq 1 200",
    "fail": "echo out; echo err >&2; exit 3",
    "failmany": "seq 1 40; exit 1",
    "silent": "true",
    "tabs": "printf 'a\\tb\\tc\\n\\n\\n1\\t2\\t3\\n\\n'",
    "lead": "printf '\\n\\n   lead\\n'",
}.items():
    tools.ask(n, B(c, description="Run " + n), ok, ctrlo=True)
tools2 = S()
E = lambda p, o, n, **k: call("Edit", file_path=W + "/" + p, old_string=o, new_string=n, **k)
Wr = lambda p, c: call("Write", file_path=W + "/" + p, content=c)
R = lambda p, **k: call("Read", file_path=W + "/" + p, **k)
big = "".join(f"line {i}\n" for i in range(1, 41))
tools2.ask("read", R("a.txt"), ok, ctrlo=True)
tools2.ask("edit", E("a.txt", "line 5\n", "line five\nline 5b\n"), ok, colours=True)
tools2.ask("editall", E("a.txt", "line", "row", replace_all=True), ok)
tools2.ask("editws", E("a.txt", "row 7\n", "\trow 7  \n"), ok)
tools2.ask("editdel", E("a.txt", "row 9\nrow 10\n", ""), ok)
tools2.ask("editlong", E("a.txt", "row 12", "q" * 260), ok)
tools2.ask("editcjk", E("a.txt", "row 13", "行 13 日本語 🎉"), ok)
tools2.ask("editfail", E("a.txt", "nowhere", "x"), ok, ctrlo=True)
tools2.ask("writenew", Wr("n.txt", big), ok, ctrlo=True)
tools2.ask("writeempty", Wr("e.txt", ""), ok)
tools2.ask("writeover", Wr("n.txt", big.replace("line 3\n", "LINE 3\n")), ok)
tools2.ask("writesame", Wr("n.txt", big.replace("line 3\n", "LINE 3\n")), ok)
tools2.ask("writeonel", Wr("o.txt", "no newline"), ok)
tools2.ask("writego", Wr("m.go", "package main\n\nfunc main() {\n\tprintln(\"x\") // c\n}\n"), ok, colours=True)
tools3 = S()
par = calls(("Read", {"file_path": W + "/a.txt"}), ("Read", {"file_path": W + "/none.txt"}),
            ("Bash", {"command": "echo hi"}), ("Bash", {"command": "false"}))
tools3.ask("parallel", par, ok, ctrlo=True)
tools3.ask("unknown", call("NoSuchTool", x=1), ok, ctrlo=True)
tools3.ask("badinput", call("Bash", cmd="ls"), ok, ctrlo=True)
tools3.ask("textcall", {"content": [{"type": "text", "text": "First I look."}, {"type": "tool_use", "name": "Read", "input": {"file_path": W + "/a.txt"}}]},
           {"content": [{"type": "text", "text": "Then I run."}, {"type": "tool_use", "name": "Bash", "input": {"command": "echo x"}}]}, text("Done **now**."), ctrlo=True)
tools3.ask("multi", B("cd sub 2>/dev/null\nfor i in 1 2; do\n  echo $i\ndone", description="Loop\nwith newline"), ok, ctrlo=True)
tools3.ask("heredoc", B("cat <<'EOF'\n# not a comment\nEOF"), ok, ctrlo=True)
tools3.ask("comment", B("# List the files\nls"), ok, ctrlo=True)
tools3.ask("image", R("p.png"), ok, ctrlo=True)
tools3.ask("todo", call("TodoWrite", todos=[{"content": "Do **a** `b`", "status": "completed", "activeForm": "Doing a"}, {"content": "日本 " * 30, "status": "in_progress", "activeForm": "Working " * 20}, {"content": "c", "status": "pending", "activeForm": "C"}]), ok, ctrlo=True)
write("scrtool", "Unusual tool calls and results, normal and detailed view.", {"bash": tools, "files": tools2, "mixed": tools3},
      files={"a.txt": big, "sub/x": "x\n", "p.png": "not a png"},
      args=["--permission-mode", "acceptEdits", "--allowedTools", "Bash", "Read", "TodoWrite"])

perm = {}
P = {
 "multi": B("for f in *; do\n  touch \"$f\"\ndone", description="Touch all"),
 "long": B("touch " + " ".join(f"file{i}.txt" for i in range(60)), description="A long description " * 8),
 "nodesc": B("touch x"),
 "heredoc": B("cat > h.txt <<EOF\none\n\ttwo\nEOF", description="Write"),
 "ctl": B("touch 'a\x1b[31mb'  \u202e x", description="odd \x07 chars"),
 "sedi": B("sed -i 's/line/row/' a.txt", description="Sed"),
 "redir": B("echo a > /etc/zz-nope", description="Outside"),
 "compound": B("mkdir d && cd d && npm install && git push", description="Several"),
 "subst": B("touch $(date +%s) `id -u`", description="Subst"),
 "write": Wr("w.txt", big), "over": Wr("a.txt", "short\n"), "empty": Wr("e.txt", ""),
 "edit": E("a.txt", "line 5\n", "line five " + "long " * 40 + "\n"),
 "outw": call("Write", file_path="/etc/zz-nope", content="x\n"),
 "outr": call("Read", file_path="/etc/hostname"),
 "fetch": call("WebFetch", url="http://127.0.0.1:9/x?q=" + "y" * 100, prompt="What? " * 30),
}
for size in ("120x50", "60x30"):
    ks = list(P)
    for part in range(3):
        s = S(size, True)
        for k in ks[part::3]:
            s.ask(k, P[k], keys=["Tab", "C-e"], settle=1200)
            s.key("Escape").key("Escape")
        perm[f"p{part}-{size[:-3]}"] = s
write("scrperm", "Permission prompts of unusual calls.", perm, files={"a.txt": big},
      args=["--permission-mode", "default"])

def q(question, header, opts, multi=False):
    return {"question": question, "header": header, "multiSelect": multi,
            "options": [{"label": l, "description": d, **({"preview": p} if p else {})} for l, d, p in opts]}
Q = {
 "plain": [q("Which one?", "Pick", [("A", "first", None), ("B", "second", None)])],
 "long": [q("Which **one** of `these` " * 12 + "?", "Averylonghead", [("Option " * 12, "words " * 40, None), ("日本語", "説明 " * 30, None), ("C", "", None), ("D", "d", None)])],
 "multi": [q("Several?", "Many", [("A", "a", None), ("B", "b", None), ("C", "c", None)], True)],
 "three": [q("One?", "H1", [("A", "a", None), ("B", "b", None)]), q("Two?", "H2", [("C", "c", None), ("D", "d", None)], True), q("Three?", "H3", [("E", "e", None), ("F", "f", None)])],
 "preview": [q("Layout?", "Prev", [("A", "a", "+---+\n| A |\n+---+"), ("B", "b", "x" * 100 + "\n" * 30 + "end")])],
}
qs = {}
for size in ("120x50", "60x30"):
    s = S(size, True)
    for k in Q:
        s.ask(k, call("AskUserQuestion", questions=Q[k]), settle=1200)
        for i, key in enumerate(["Down", "Space", "Tab", "Right", "Down", "Down", "Enter"]):
            s.key(key, f"{k}-{i}{key}")
        s.key("Escape").key("Escape").key("C-u")
    qs["q" + size[:-3]] = s
write("scrask", "AskUserQuestion with unusual questions.", qs)

# ---- second set: the exact limits of what the first one showed ----
lines = lambda n, w="line": "".join(f"{w} {i}\n" for i in range(1, n + 1))
files2 = {"a.txt": lines(41), "b.txt": lines(200), "c.txt": lines(700), "nonl.txt": "x\ny", "blank.txt": "", "dup.txt": "a\na\n",
          "tab.txt": "\tone\n\t\ttwo\tx\n", "t60.txt": "x\n" * 60}
e2 = S("120x100", True)
for n in ("a", "b", "c", "dup", "nonl", "blank", "tab"):
    e2.ask("rd" + n, R(n + ".txt"), settle=900, ctrlo=(n in ("nonl", "blank", "dup")))
e2.ask("dupfail", E("dup.txt", "a", "b"), ctrlo=True)
e2.ask("same", E("dup.txt", "a", "a"), ctrlo=True)
e2.ask("miss", E("nofile.txt", "a", "b"), ctrlo=True)
e2.ask("unread", E("t60.txt", "x", "y"), ctrlo=True)
e2.ask("all41", E("a.txt", lines(41), lines(41, "row")))
e2.ask("all200", E("b.txt", lines(200), lines(200, "row")))
e2.ask("all700", E("c.txt", lines(700), lines(700, "row")))
e2.ask("wover", Wr("a.txt", lines(60, "new")), ctrlo=True)
e2.ask("wsame", Wr("a.txt", lines(60, "new")), ctrlo=True)
e2.ask("wempty", Wr("z.txt", ""), ctrlo=True)
e2.ask("w11", Wr("w11.txt", lines(11)))
e2.ask("w10", Wr("w10.txt", lines(10)))
e2.ask("wnl", Wr("wnl.txt", "\n\na\n\n"))
b2 = S("120x100", True)
for n, c, d in [
    ("words", "seq 1 300 | tr '\\n' ' '", None), ("ones", "printf 'a %.0s' $(seq 1 200)", None),
    ("cr", "printf 'ab\\rc\\r\\nd\\re\\n'", None), ("crx", "printf 'a\\bb\\r\\r\\nlong line\\rxx\\n'", None),
    ("tabs", "printf '\\ta\\tb\\n12345678\\tc\\n'", None), ("errtab", "printf 'a\\tb\\n' >&2; exit 3", None),
    ("cmd200", "echo " + "a " * 100, None), ("cmd400", "echo " + "abc " * 100, None), ("cmdx", "echo " + "x" * 400, None),
    ("cmd3", "echo 1\necho 2\necho 3\necho 4", None), ("desc200", "true", "word " * 40), ("descnl", "true", "one\ntwo\nthree"),
    ("cmdlead", "\n  echo a\n\techo b\n", None), ("cmdblank", "echo a\n\necho b", None),
]:
    b2.ask(n, B(c, **({"description": d} if d else {})), ctrlo=True)
write("scrtool2", "Limits of tool rows.", {"files": e2, "bash": b2}, files=files2,
      args=["--permission-mode", "acceptEdits", "--allowedTools", "Bash", "Read"])

A2 = [("A", "first", None), ("B", "second", None)]
Q2 = {
 "shortmd": [q("Use **bold** `x`?", "H", A2)], "nl": [q("One\nTwo?", "H", A2)],
 "ones": [q("a " * 150, "H", [("b " * 100, "c " * 150, None), ("x" * 200, "y" * 200, None)])],
 "fit": [q("w" * 57, "H", [("w" * 57, "w" * 57, None), ("B", "one\ntwo", None)])],
 "desc1": [q("Which?", "H", [("A", "word " * 30, None), ("B", "b", None)])],
 "mones": [q("Which?", "H", [("b " * 100, "c " * 150, None), ("B", "b", None)], True)],
 "mthree": [q("One " * 40, "H1", [("A", "a", None), ("B", "b", None)], True), q("Two?", "H2", [("C", "c", None), ("D", "d", None)])],
}
KQ = {
 "kup": ("fit", ["Up", "Up", "Down", "Down", "Down", "Down", "Enter", "Enter", "Tab", "Up"]),
 "knum": ("desc1", ["3", "Enter", "x", "Up", "Down", "Enter"]),
 "kmulti": ("mones", ["Tab", "Tab", "Up", "Up", "BTab", "Tab", "Enter"]),
 "kmulti2": ("mones", ["Down", "Down", "Tab", "Up", "Enter", "Enter"]),
 "kthree": ("mthree", ["Down", "Down", "Enter", "Down", "Down", "Enter", "Right", "Enter"]),
 "kthree2": ("mthree", ["Tab", "Down", "Down", "Enter", "Tab", "Tab", "Enter"]),
}
qs2 = {}
for size in ("120x60", "60x60", "44x40"):
    s = S(size, True)
    for k in Q2:
        s.ask(k, call("AskUserQuestion", questions=Q2[k]), settle=1000)
        s.key("Escape").key("Escape").key("C-u")
    qs2["w" + size[:-3]] = s
s = S("100x60", True)
for k, (b, keys) in KQ.items():
    s.ask(k, call("AskUserQuestion", questions=Q2[b]), settle=1000)
    for i, key in enumerate(keys):
        s.key(key, f"{k}-{i}{key}", settle=500)
    s.key("Escape").key("Escape").key("C-u")
qs2["keys"] = s
write("scrask2", "Questions: widths, gutter and keys.", qs2)

P2 = {
 "fshort": (call("WebFetch", url="http://e.invalid/", prompt="p"), ["Tab", "Down", "Tab", "x", "Down", "Tab"]),
 "fnl": (call("WebFetch", url="http://e.invalid/", prompt="a\nb"), []),
 "descnl": (B("touch x", description="one\ntwo"), []),
 "desc119": (B("touch x", description="w" * 119), []),
 "cmdlong": (B("touch " + "w" * 300), []),
 "cmdwords": (B("touch " + "a " * 150), ["Tab", "h", "i", "C-a", "y", "C-e", "z", "C-u"]),
 "cdgit": (B("cd sub && git status"), []), "cdgit2": (B("mkdir d; git push"), []), "cdgit3": (B("cd /tmp && git log"), []),
 "hd": (B("cat > h.txt <<EOF\na\nEOF"), []), "hdq": (B("cat > h.txt <<'EOF'\na\nEOF"), []), "hdpy": (B("python3 - <<EOF\nprint(1)\nEOF"), []),
 "subst": (B("touch $(date)"), []), "tick": (B("touch `date`"), []), "esc": (B("touch 'a\x1b[31mb'"), []), "bidi": (B("touch '\u202ex'"), []), "bel": (B("touch 'a\x07b'"), []),
 "nbsp": (B("touch a\u00a0b"), []), "zw": (B("touch a\u200bb"), []),
 "w30": (Wr("w30.txt", lines(30)), ["Tab"]), "w100": (Wr("w100.txt", lines(100)), []), "wempty": (Wr("we.txt", ""), []),
 "eall": (E("a.txt", lines(41), lines(41, "row")), []),
}
ps2 = {}
for size in ("120x50", "60x24"):
    ks = list(P2)
    for part in range(3):
        s = S(size, True)
        s.ask("rd", R("a.txt"), settle=900)
        for k in ks[part::3]:
            s.ask(k, P2[k][0], keys=P2[k][1], settle=1100)
            s.key("Escape").key("Escape").key("C-u")
        ps2[f"p{part}-{size[:-3]}"] = s
write("scrperm2", "Permission prompts: reasons, gutter, heights and keys.", ps2, files={"a.txt": lines(41), "sub/x": "x\n"},
      args=["--permission-mode", "default"])

# ---- third set: questions against the height of the screen, and focus ----
wide = lambda n, rows: [(f"Opt {i}", "word " * (10 * rows), None) for i in range(1, n + 1)]
Q3 = {
 "o2r1": [q("Which?", "H", wide(2, 1))], "o4r1": [q("Which?", "H", wide(4, 1))], "o4r2": [q("Which?", "H", wide(4, 2))],
 "o2r5": [q("Which?", "H", wide(2, 5))], "o2r9": [q("Which?", "H", wide(2, 9))], "o4r5": [q("Which?", "H", wide(4, 5))],
 "q5o4": [q("Why " * 60, "H", wide(4, 1))], "m4r2": [q("Which?", "H", wide(4, 2), True)],
 "o1r14": [q("Which?", "H", [("A", "word " * 140, None), ("B", "b", None)])], "o2r14": [q("Which?", "H", [("B", "b", None), ("A", "word " * 140, None)])],
}
K3 = {
 "mt3": ("m3", ["Down", "Down", "BTab", "Down", "Down", "Down", "BTab", "Tab", "Tab", "Up", "Tab", "BTab", "BTab"]),
 "mtext": ("m3", ["3", "h", "Up", "Down", "Tab", "Enter", "Left", "Enter", "Enter"]),
 "mnone": ("m3", ["Tab", "Enter", "Down", "Enter"]), "mnone2": ("m3", ["Tab", "Enter", "Enter"]),
 "s2": ("s2", ["Tab", "Tab", "Tab", "BTab", "Up", "Down", "Down", "Tab", "BTab", "Enter", "a", "Tab", "BTab", "Enter", "Enter"]),
 "s2b": ("s2", ["Right", "Down", "Down", "Down", "BTab", "Left", "Right", "Escape"]),
 "ms": ("ms", ["Tab", "Tab", "Tab", "BTab", "Down", "Down", "Down", "Tab", "BTab", "Up", "Enter", "Enter"]),
}
Q3k = {"m3": [q("Which?", "H", A2, True)], "s2": [q("One?", "H1", A2), q("Two?", "H2", A2)], "ms": [q("One?", "H1", A2, True), q("Two?", "H2", A2, True)]}
qs3 = {}
for size in ("60x16", "60x20", "60x24", "60x32"):
    s = S(size, True)
    for k in Q3:
        s.ask(k, call("AskUserQuestion", questions=Q3[k]), settle=1000)
        s.key("Down", k + "-dn", settle=500)
        s.key("Escape").key("Escape").key("C-u")
    qs3["h" + size[3:]] = s
for g in (("mt3", "mtext"), ("mnone", "mnone2", "s2"), ("s2b", "ms")):
    s = S("100x40", True)
    for k in g:
        b, keys = K3[k]
        s.ask(k, call("AskUserQuestion", questions=Q3k[b]), settle=1000)
        for i, key in enumerate(keys):
            s.key(key, f"{k}-{i}{key}", settle=500)
        s.key("Escape").key("Escape").key("C-u")
    qs3["k" + g[0]] = s
write("scrask3", "Questions: heights and focus.", qs3)

# ---- typed answers: where the text of "Type something else" wraps ----
s = S("44x40", True)
for k, b in (("tys", "s2"), ("tym", "m3")):
    s.ask(k, call("AskUserQuestion", questions=Q3k[b]), settle=1000)
    s.key("3", k + "-0", settle=400)
    for i, t in enumerate(["a long answer that has to wrap past the edge", " of a narrow pane and " + "w" * 50]):
        s.key(t, f"{k}-{i+1}", settle=600)
    s.key("Up", k + "-up", settle=400).key("Down", k + "-down", settle=400).key("Home", k + "-home", settle=400).key("Enter", k + "-enter", settle=600)
    s.key("Escape").key("Escape").key("C-u")
write("scrask4", "Questions: typed answers.", {"w44": s})

# ---- how many options a low screen shows ----
none = lambda n: [(f"Opt {i}", "", None) for i in range(1, n + 1)]
Q5 = {"o4r0": [q("Which?", "H", none(4))], "o3r0": [q("Which?", "H", none(3))], "o4r1": Q3["o4r1"], "o4r2": Q3["o4r2"],
      "m4r0": [q("Which?", "H", none(4), True)], "m4r1": [q("Which?", "H", wide(4, 1), True)], "q9o4": [q("Why " * 110, "H", none(4))]}
qs5 = {}
for size in ("60x10", "60x12", "60x14", "60x17", "60x18"):
    s = S(size, True)
    for k in Q5:
        s.ask(k, call("AskUserQuestion", questions=Q5[k]), settle=900)
        for i in range(3): s.key("Down", settle=250)
        s.key("Down", k + "-d4", settle=400).key("Up", settle=250).key("Up", settle=250).key("Up", k + "-u3", settle=400)
        s.key("Escape").key("Escape").key("C-u")
    qs5["h" + size[3:]] = s
write("scrask5", "Questions: number of options on a low screen.", qs5)

# ---- typing on an option row, ticks with typed text, the review page ----
K6 = [
 ("m1", "m3", ["1", "Down", "h", "i", "Up", "Tab", "Enter"]), ("m2", "m3", ["3", "3", "3", "Tab", "Enter", "Left", "Up", "BSpace", "BTab"]),
 ("m4", "m3", ["h", "BSpace", "3", "Up", "3", "Up", "BTab", "2", "j", "Space", "x", "Tab", "Enter"]),
 ("r1", "m3", ["Tab", "Enter", "Up", "Down", "Down", "Tab", "BTab", "Right", "Left", "1", "Tab", "Enter"]),
 ("s1", "s2", ["b", "c", "Up", "1", "Down", "2", "Up", "Tab", "Up", "Down", "Down", "Left", "2", "2"]),
 ("s3", "s2", ["j", "k", "n", "Space", "BTab", "Left", "3", "z", "Up", "3", "Left", "BTab", "Enter"]),
 ("x1", "ms", ["1", "Down", "Down", "Tab", "Left", "Right", "Space", "x", "Enter", "BTab", "Left", "Up", "Up", "BTab", "Up", "Right", "Right", "2"]),
 ("x2", "ms", ["3", "Tab", "h", "Down", "Enter", "Enter"]),
]
qs6 = {}
for n, b, keys in K6:
    s = S("100x40", True)
    s.ask(n, call("AskUserQuestion", questions=Q3k[b]), settle=1000)
    for i, key in enumerate(keys): s.key(key, f"{n}-{i:02d}{key}", settle=500)
    qs6[n] = s
write("scrask6", "Questions: typing, ticks and the review page.", qs6)

# ---- a note on an option, and what the call's row says then ----
s = S("100x40", True)
s.ask("nt1", call("AskUserQuestion", questions=[q("Which?", "H", A2)]), settle=1000)
for i, key in enumerate(["h", "i", "Up", "Enter"]): s.key(key, f"nt1-{i}{key}", settle=700)
s.ask("nt2", call("AskUserQuestion", questions=Q3k["s2"]), settle=1000)
for i, key in enumerate(["h", "Up", "1", "2", "1"]): s.key(key, f"nt2-{i}{key}", settle=700)
s.ask("nt3", call("AskUserQuestion", questions=Q3k["m3"]), settle=1000)
for i, key in enumerate(["1", "Tab", "Enter"]): s.key(key, f"nt3-{i}{key}", settle=700)
write("scrask7", "Questions: notes.", {"n": s})

# ---- typed text after a decline ----
qs8 = {}
for n, b, keys in [("d1", "s2", ["a", "Up", "1", "b", "Escape"]), ("d2", "s2", ["a", "Up", "Right", "b", "Up", "Left", "Escape"]), ("d3", "ms", ["a", "Up", "3", "Tab", "b", "Escape"]),
                   ("d4", "s2", ["a", "Enter", "Escape"]), ("d5", "s2", ["a", "b", "Up", "Down", "Escape"])]:
    s = S("100x40", True)
    s.ask(n, call("AskUserQuestion", questions=Q3k[b]), settle=1000)
    for i, key in enumerate(keys): s.key(key, f"{n}-{i}{key}", settle=700)
    qs8[n] = s
write("scrask8", "Questions: typed text after a decline.", qs8)
