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

# ---- the reason line and the answers of shell prompts ----
P3 = {
 "qsub": 'echo "$(touch x)"', "qsub2": 'touch "a$(echo x)"', "qtick": 'touch "`echo x`"', "mkq": 'mkdir "d/$(echo x)"', "grp": "(touch x)", "brace": "{ touch x; }",
 "redq": 'echo a > "$(echo x)"', "redu": "echo a > $(echo x)", "psub": "touch <(echo a)", "arith": "touch $((1+1))", "arithq": 'touch "$((1+1))"', "sub2": "touch x && echo $(date)",
 "sglq": "touch '$(date)'", "escd": "touch \\$x", "var": "touch $FOO", "varq": 'touch "$FOO"', "varn": "touch ${FOO}", "assign": "A=1; touch $A", "hdplain": "cat > h <<EOF\na $X\nEOF",
 "hddash": "cat > h <<-EOF\n\ta\n\tEOF", "hddq": 'cat > h <<"EOF"\na\nEOF', "hdbs": "cat > h <<\\EOF\na\nEOF", "hdcat": "cat <<EOF\na\nEOF", "hstr": "touch x <<< a", "hdvar": "touch $X <<EOF\na\nEOF",
 "gitcd": "git status && cd sub", "cdgitC": "cd sub; git -C . log", "cdnpm": "cd sub && npm install", "pushgit": "pushd sub && git status", "cdsubsh": "(cd sub && git status)", "cddot": "cd . && git status", "cdws": "cd WSDIR && git status",
 "cdgitp": "cd sub\ngit commit -m x", "cdhg": "cd sub && hg status", "cdgh": "cd sub && gh pr list", "cdtouch": "cd sub && touch y && git add y", "gitalone": "git commit -m x", "envgit": "cd sub && X=1 git status",
 "nbspq": "touch 'a\u00a0b'", "emsp": "touch a\u2003b", "ideo": "touch a\u3000b", "bom": "touch a\ufeffb", "zwj": "touch a\u200db", "wj": "touch a\u2060b", "shy": "touch a\u00adb", "lsep": "touch a\u2028b", "lrm": "touch a\u200eb", "nnbsp": "echo a\u202fb",
 "nbspcat": "cat a.txt\u00a0", "bidiq": "touch '\u202ex' $(date)", "forl": "for i in 1 2; do touch $i; done", "ifl": "if true; then touch x; fi", "whl": "while read l; do touch $l; done < a.txt", "fn": "f() { touch x; }; f", "case": "case a in a) touch x;; esac",
 "bg": "touch x &", "glob": "touch *.x", "tilde": "touch ~root/x", "evalc": "eval touch x", "srcc": "source sub/x", "xargsc": "echo a | xargs touch", "ansi": "touch $'a\\nb'", "loc": 'touch $"a"', "bslnl": "touch a \\\n b", "cmt": "touch x # 'q", "nlhash": "touch 'a\n# b'",
 "test": "[[ -f x ]] && touch x", "neg": "! touch x", "timec": "time touch x", "fd": "touch x 2>&1", "amp": "touch x &> log", "clob": "echo a >| x", "rw": "touch x <> y", "coproc": "coproc touch x", "sudo": "sudo touch x", "env": "env A=1 touch x", "exec": "exec touch x",
}
ps3 = {}
for size in ("120x50",):
    ks = list(P3)
    for part in range(12):
        s = S(size, True)
        s.ask("rd", R("a.txt"), settle=900)
        for k in ks[part::12]:
            s.ask(k, B(P3[k].replace("WSDIR", W)), settle=1000)
            s.key("Escape").key("Escape").key("C-u")
        ps3[f"p{part}-{size[:-3]}"] = s
write("scrperm3", "Permission prompts: the reasons and answers of shell commands.", ps3, files={"a.txt": lines(41), "sub/x": "x\n"},
      args=["--permission-mode", "default"])

P4 = {
 "touchd": 'touch "d/$(echo x)"', "cpd": 'cp a.txt "d/$(echo x)"', "mkw": 'mkdir "$(echo x)"', "mkv": 'mkdir "d/$X"', "touchv": 'touch d/$X', "mka": "mkdir $((1+1))", "toucha": "touch a$((1+1))", "echoa": "echo $((1+1)) > y", "catda": "cat d$((1+1))",
 "o1": 'touch $X $(date)', "o2": 'touch $(date) $X', "o3": 'touch "$(date)" $X', "o4": "touch $X; (touch y)", "o5": "(touch y); touch $X", "o6": "touch $X > $(echo y)", "o7": "touch $'a' $X", "o8": "touch a\u00a0b $X", "o9": "eval $X", "o10": "$X a", "o11": "eval $(echo a)", "o12": "cd sub && git status $X", "o13": "cd sub && git log $(date)", "o14": "touch *.x $X", "o15": "touch *.x '$y'", "o16": "touch ~root/* ",
 "o17": "cat <<EOF > $X\na\nEOF", "o18": "cat <<EOF\n$(date)\nEOF", "o19": "echo $X <<'EOF'\n$(date)\nEOF", "o20": "if [ $X ]; then (touch y); fi", "o21": "for i in $X; do touch y; done", "o22": "while true; do touch $X; done", "o23": "until false; do touch y; done", "o24": "select i in a; do touch y; done", "o25": "for ((i=0;i<2;i++)); do touch y; done", "o26": "((x++)); touch y", "o27": "[[ $X ]] && touch y", "o28": "[ -f *.x ] && touch y",
 "e1": ". sub/x", "e2": "command touch x", "e3": "builtin cd sub", "e4": "trap 'touch x' EXIT", "e5": "alias x=y", "e6": "enable -n cd", "e7": "exec > log", "e8": "exec", "e9": "bash -c 'touch x'", "e10": "sh x.sh", "e11": "nohup touch x", "e12": "timeout 5 touch x", "e13": "let x=1", "e14": "declare -x A=1", "e15": "export A=1", "e16": "read x", "e17": "set -e; touch x", "e18": "shopt -s extglob", "e19": "unset A", "e20": "printf -v x y", "e21": "mapfile x", "e22": "nice touch x", "e23": "find . -exec touch x \\;", "e24": "hash -p /x y", "e25": "bind x", "e26": "complete -C x y", "e27": "fc -l", "e28": "jobs", "e29": "kill 99999999", "e30": "wait", "e31": "local x=1", "e32": "watch ls", "e33": "zsh -c x", "e34": "node -e 1", "e35": "stdbuf -o0 touch x",
 "gl1": "rm *.x", "gl2": "rm sub/?", "gl3": "rm [ab]", "gl4": "echo a > *.x", "gl5": "cp a.txt s*", "gl6": "cp *.x sub", "gl7": "mv *.x sub", "gl8": "mkdir a*", "gl9": "chmod 600 *.x", "gl10": "sed -i s/a/b/ *.x", "gl11": "touch {a,b}", "gl12": "rm '*.x'", "gl13": "touch x*/y", "gl14": "tee *.x", "gl15": "ln -s a.txt b*",
 "t1": "rm ~root/x", "t2": "cat ~root/x", "t3": "touch ~+/x", "t4": "ls ~-", "t5": "echo a > ~root/x", "t6": "touch ~/x", "t7": "touch '~root/x'",
 "p1": "rm '$x'", "p2": "echo a > '$x'", "p3": "cat '$x'", "p4": "cp a.txt '$x'", "p5": "mkdir '`x`'", "p6": "touch 'a%b'", "p7": "touch 'a!b'", "p8": "sed -i s/a/b/ '$x'", "p9": "touch '=x'", "p10": "touch =x",
 "h1": "touch 'a\n#b'", "h2": "touch 'a\n#'", "h3": "echo 'a\n# b'", "h4": 'touch "a\n # b"', "h5": "python3 -c 'a\n# b'", "h6": "git commit -m 'a\n# b'", "h7": "touch x # a\ntouch y", "h8": "touch x\n# a 'q\ntouch y",
 "g1": "cd sub; touch x; git status", "g2": "cd sub && gitk", "g3": "cd sub && /usr/bin/git status", "g4": "cd sub && sudo git status", "g5": "cd sub && echo git", "g6": "cd sub & git status", "g7": "cd sub | git status", "g8": "cd ./sub/.. && git status", "g9": "cd && git status", "g10": "cd - && git status", "g11": "cd sub && jj status", "g12": "popd; git status", "g13": "cd $X && git status", "g14": "cd sub && xargs git status", "g15": "git -C sub status", "g16": "cd sub && git --version", "g17": "cd ~ && git status", "g18": "cd WSDIR/sub && git status", "g19": "cd . && git commit -m x",
 "gh1": "gh pr list", "gh2": "gh api x", "u1": "ls\u00a0a.txt", "u2": "ls '\u00a0'", "u3": "ls \u200b", "u4": "ls \u200a", "u5": "ls \u1680", "u6": "ls \u180e", "u7": "ls \u205f", "u8": "ls \u2800", "u9": "ls \u3164", "u10": "ls \u200c", "u11": "ls \u2029", "u12": "ls \u0085", "u13": "ls \u061c", "u14": "ls \ufffc",
 "r1": "touch x >&y", "r2": "touch x >& $X", "r3": "touch x 3<&0", "r4": "cat <> a.txt", "r5": "touch x {fd}>y", "r6": "cat < $X", "r7": "cat < a.txt", "r8": "cat <<< $X", "r9": "cat <<< $(date)", "r10": "echo a > x > y",
 "a1": "A=$(date) touch x", "a2": "A=(1 2); touch x", "a3": "A[0]=1; touch x", "a4": "A+=1; touch x", "a5": "A=$X; touch y", "a6": "PATH=/x touch y", "a7": "LD_PRELOAD=x touch y", "a8": "A='$x' touch y",
}
ps4 = {}
for part in range(14):
    s = S("120x50", True)
    s.ask("rd", R("a.txt"), settle=900)
    for k in list(P4)[part::14]:
        s.ask(k, B(P4[k].replace("WSDIR", W)), settle=900)
        s.key("Escape").key("Escape").key("C-u")
    ps4[f"p{part}-120"] = s
write("scrperm4", "Permission prompts: which reason comes first.", ps4, files={"a.txt": lines(41), "sub/x": "x\n"}, args=["--permission-mode", "default"])

# The same commands in print mode, which refuses them: what the model reads.
def write_print(name, desc, cmds, args=("--permission-mode", "default")):
    ks = list(cmds)
    for part in range(0, len(ks), 40):
        rules = [{"name": f"s{i:02}", "match": {"prompt": "parity " + name, "step": i, "tools": True},
                  "reply": B(cmds[k].replace("WSDIR", W), description=k)} for i, k in enumerate(ks[part:part + 40])]
        n = f"{name}{part // 40}"
        json.dump({"name": n, "description": desc, "prompt": f"parity {name}: go", "modes": ["stream-json"], "ci": False, "timeout": 300,
                   "args": list(args), "files": {"a.txt": lines(41), "sub/x": "x\n"},
                   "script": {"rules": rules, "default": text("ok.")}}, open(os.path.join(out, n + ".json"), "w"))
write_print("prnreason", "Refused shell commands in print mode: the reasons.", {**P3, **P4})

P5 = {
 "hr1": "cat <<'EOF' > h\na\nEOF", "hr2": "cat <<'EOF' | grep a\na\nEOF", "hr3": "cat <<'EOF' && touch y\na\nEOF", "hr4": "cat <<EOF > h\na\nEOF", "hr5": "cat <<'EOF' >> h\na\nEOF", "hr6": "cat <<'EOF' 2>&1\na\nEOF", "hr7": "tee h <<'EOF'\na\nEOF", "hr8": "tee h <<'EOF' > /dev/null\na\nEOF", "hr9": "cat <<'A' <<'B'\na\nA\nb\nB", "hr10": "cat > h <<'EOF' && touch y\na\nEOF", "hr11": "cat <<'EOF' 2>/dev/null\na\nEOF", "hr12": "cat <<'EOF'; touch y\na\nEOF", "hr13": "cat <<'EOF'\na\nEOF\ntouch y", "hr14": "cat > h <<'EOF'\na\nEOF\ncat > i <<EOF\na\nEOF", "hr15": "git commit -F - <<'EOF'\na\nEOF", "hr16": "cat <<'EOF'\n$X `x`\nEOF", "hr17": "touch $X; cat <<EOF\na\nEOF", "hr18": "cat <<EOF; touch $X\na\nEOF", "hr19": "cat <<EOF\na\nEOF\ntouch $X",
 "q1": "touch 'a\n# b' $X", "q2": "touch a\u00a0b 'a\n# b'", "q3": "eval x; touch $X", "q4": "eval x && (touch y)", "q5": "(eval x)", "q6": "(touch y); eval x", "q7": "(touch y); { touch x; }", "q8": "{ touch x; }; (touch y)", "q9": "(cd sub && git status) && touch $'a'", "q10": "cd sub && git status && eval x", "q11": "cd sub && git status && rm *.x", "q12": "eval x; touch '$y'", "q13": "touch '$y' ~root/x", "q14": "touch ~root/x '$y'", "q15": "touch ~root/x $((1+1))", "q16": "touch {a,b} $X", "q17": "touch $X {a,b}", "q18": "touch {a,b} $(x)", "q19": "touch {a,b} '$y'", "q20": "(touch y) | cat", "q21": "(touch y) > z", "q22": "echo a | (cat)", "q23": "(ls)", "q24": "{ ls; }", "q25": "if true; then ls; fi", "q26": "for i in 1 2; do echo $i; done", "q27": "for i in a b; do ls; done", "q28": "while false; do ls; done", "q29": "! ls", "q30": "case a in a) ls;; esac", "q31": "ls; touch {1..3}", "q32": "echo `date`", "q33": "A=$(date); touch x", "q34": "A=$(date); touch $A", "q35": "A=$(touch x)", "q36": "A=`date`", "q37": 'A="$(date)" touch x', "q38": 'A="$(date)"; echo a', "q39": "A=$'x'; touch x", "q40": "X=1 Y=2", "q41": "echo ${X:-1}", "q42": 'echo "${X}"', "q43": "echo $? ", "q44": "echo $1", "q45": "echo $@", "q46": "echo $$", "q47": "echo $#", "q48": "echo $!", "q49": "echo ${#X}", "q50": "echo $RANDOM", "q51": "echo $PWD", "q52": "touch $PWD/x", "q53": "touch $HOME/x", "q54": "echo $((X+1))", "q55": "echo $[1+1]", "q56": "ls $(pwd)", "q57": "cat <(echo a)", "q58": "tee >(cat)", "q59": "touch x; echo $?",
 "wex": "WLIST",
}
del P5["wex"]
W5 = "abort addpath autoload aspell batch at bg bye chroot command compgen compopt compctl coproc dirs disown disable emulate entr env expect exit false fc fg flock functions getopts git-shell help history if inotifywait ionice kill let limit local logout ltrace make mapfile noglob nocorrect nohup parallel perf popd pushd print printf readarray readonly rehash remsh return rexec rsh rsync runuser sched script screen setarch setopt setsid shift shopt ssh strace su suspend sysopen sysread syswrite systemd-run taskset times tmux true ts ttyctl type typeset ulimit umask unalias unfunction unhash unlimit unsetopt unshare until vared vim wait whence where which xterm zcompile zf_rm zle zmodload zparseopts zregexparse zselect zsocket zstat zstyle ztcp busybox doas pkexec unbuffer caffeinate chronic nsenter firejail proot fakeroot".split()
for i, w in enumerate(W5): P5["w_" + w] = w + (" ls" if w not in ("if", "until") else " ls; then ls; fi" if w == "if" else " true; do ls; done")
P5.update({"w_jobsx": "jobs -x ls", "w_printP": "print -P x", "w_xargsv": "xargs -I{} {}", "w_awk1": "awk 'BEGIN{system(\"ls\")}'", "w_awk2": "awk -f x.awk a.txt", "w_jq": "jq -n 'input_filename' --slurpfile a b", "w_proc": "cat /proc/1/environ", "w_dashvar": "ls '-l'", "w_and": "ls &&", "w_pipe": "| ls", "w_semi": "; ls", "w_dsemi": "ls;; ls", "w_kw": "then ls", "w_do": "done", "w_backsl": "\\ls", "w_quoted": "'ls'", "w_eq": "=ls", "w_dots": "cat sub/../a.txt", "w_dots2": "rm sub/../a.txt", "w_unc": "ls //host/share", "w_find": "find . -name $X", "w_findg": "find . -name *.x", "w_sort": "sort -o y a.txt", "w_cp": "cp -t sub a.txt", "w_mvf": "mv --backup a.txt b", "w_rmopt": "rm --foo x", "w_hist": "echo a!b", "w_cr": "echo a # b"})
ps5 = {}
for part in range(14):
    s = S("120x50", True)
    s.ask("rd", R("a.txt"), settle=900)
    for k in [k for k in P5 if not k.startswith("w_")][part::14]:
        s.ask(k, B(P5[k]), settle=900)
        s.key("Escape").key("Escape").key("C-u")
    ps5[f"p{part}-120"] = s
write("scrperm5", "Permission prompts: here-documents and mixed reasons.", ps5, files={"a.txt": lines(41), "sub/x": "x\n"}, args=["--permission-mode", "default"])
write_print("prnsecond", "Refused shell commands in print mode: more reasons.", P5)

P6 = {
 "a1": "while read l; do ls; done", "a2": "while true; do ls; done < a.txt", "a3": "for i in a; do ls; done > x", "a4": "if true; then ls; fi > x", "a5": "for i in a; do ls; done | cat", "a6": "while false; do ls; done | cat", "a7": "if ls; then ls; else touch x; fi", "a8": "if ls; then ls; elif ls; then ls; fi", "a9": "for i in *; do ls; done", "a10": "for i; do ls; done", "a11": "for i in a; do for j in b; do ls; done; done", "a12": "until true; do ls; done", "a13": "! touch x", "a14": "! ! ls", "a15": "time ls", "a16": "if true; then git status; cd sub; fi", "a17": "for i in a; do cd sub; done", "a18": "for i in $(ls); do ls; done", "a19": "for i in `ls`; do ls; done", "a20": "[[ -f a.txt ]]", "a21": "[[ -f a.txt ]] && ls", "a22": "[ -f a.txt ] && ls", "a23": "test -f a.txt && ls", "a24": "[[ a =~ b ]]", "a25": "if [ -f a.txt ]; then echo y; fi", "a26": "if [[ -f a.txt ]]; then echo y; fi", "a27": "while [ -f x ]; do sleep 1; done", "a28": "for i in a b; do sleep 0; done", "a29": "if true; then sleep 0; fi", "a30": "if true; then\n  ls\nfi", "a31": "for i in a\ndo\n  ls\ndone",
 "b1": 'echo "now $(date)"', "b2": 'echo "a/$(date)"', "b3": 'echo "$(date)/b"', "b4": 'ls "a b/$(x)"', "b5": 'touch "$(x)/d"', "b6": 'touch "a$(x)/b"', "b7": 'touch "a $(x)"', "b8": 'echo a > "d/$(x)"', "b9": 'git commit -m "$(date)"', "b10": 'git commit -m "a $(date) b"', "b11": 'git commit -m "$(cat <<\'EOF\'\na\nEOF\n)"', "b12": 'cat "d/$(x)"', "b13": 'python3 "d/$(x)"', "b14": 'A="d/$(x)"; ls', "b15": 'mkdir "/tmp/$(x)"', "b16": 'touch "d-$(x)"', "b17": 'touch "d/`x`"', "b18": 'echo "$((1+1))"', "b19": 'echo "a $((1+1))"', "b20": 'touch "d/$((1+1))"', "b21": 'echo "a/$X"', "b22": 'touch d/$(x)', "b23": 'touch "d/$(date; ls)"', "b24": 'touch "d/$(x)" "$(y)"', "b25": 'rm "d/$(x)"', "b26": 'mv a.txt "d/$(x)"', "b27": 'sed -i s/a/b/ "d/$(x)"',
 "c1": "cat *.txt", "c2": "ls *", "c3": "cat '$x'", "c4": "ls '~root'", "c5": "ls =x", "c6": "echo =x", "c7": "echo '$x'", "c8": "echo '*'", "c9": "echo ~root", "c10": "grep '$x' a.txt", "c11": "grep a '$x'", "c12": "find '$x'", "c13": "cat sub/..", "c14": "ls ..", "c15": "ls ../..", "c16": "cat ./../a", "c17": "ls ./sub/..", "c18": "cat ../ws/a.txt", "c19": "cat sub/../../x", "c20": "cd sub/..", "c21": "cat a..b/c", "c22": "cat 'a%b'", "c23": "head -n 1 sub/../a.txt", "c24": "echo sub/../a", "c25": "echo a > sub/../b", "c26": "find sub/..", "c27": "git diff sub/../a.txt", "c28": "cat ./sub/../a.txt", "c29": "cat WSDIR/sub/../a.txt", "c30": "cd sub && cat ../a.txt",
 "d1": "find . -name '*.x'", "d2": "find . -name \\*.x", "d3": "find * -name x", "d4": "find sub* -type f", "d5": "find . -name ?.x", "d6": "find . -path ./*.x", "d7": "awk '{print $1}' a.txt", "d8": "awk *.x", "d9": "awk '{print > \"x\"}' a.txt", "d10": "awk '{getline}' a.txt", "d11": "awk '{print | \"cat\"}' a.txt", "d12": "awk -v a=1 '{print a}' a.txt", "d13": "awk -F: '{print}' a.txt", "d14": "awk '{print}' '$x'", "d15": "jq . a.json", "d16": "jq -f x a.json", "d17": "jq 'env'", "d18": "jq -r .a a.json", "d19": "jq --rawfile a b .", "d20": "jq 'system(1)'", "d21": "jq -L . .", "d22": "cat /proc/self/environ", "d23": "echo /proc/1/environ", "d24": "ls /proc/1", "d25": "nohup touch x", "d26": "nice ls", "d27": "timeout 5 ls", "d28": "time ls", "d29": "env ls", "d30": "nohup git commit -m x", "d31": "stdbuf -o0 ls", "d32": "command -v ls", "d33": "command -p ls",
 "f1": "gh pr view 1", "f2": "gh issue list", "f3": "gh auth status", "f4": "gh repo view", "f5": "gh --version", "f6": "gh run list", "f7": "docker ps", "f8": "docker images", "f9": "hash", "f10": "hash -r", "f11": "alias", "f12": "trap -l", "f13": "trap", "f14": "bind -p", "f15": "complete -p", "f16": "enable", "f17": "let 'x=1+1'", "f18": "type eval", "f19": "command eval x", "f20": "nohup eval x", "f21": "env eval x", "f22": "'eval' x", "f23": "X=1 eval x", "f24": "/usr/bin/eval x", "f25": "ls; . x", "f26": "echo eval", "f27": "setsid", "f28": "ionice -c 3 ls", "f29": "flock x ls", "f30": "watch -n 1 ls", "f31": "chrt 1 ls", "f32": "faketime 1 ls", "f33": "catchsegv ls", "f34": "valgrind ls", "f35": "gdb ls", "f36": "numactl ls", "f37": "cpulimit ls", "f38": "prlimit ls", "f39": "sg x ls", "f40": "gosu x ls", "f41": "daemonize ls", "f42": "start-stop-daemon ls", "f43": "ld.so ls", "f44": "linux64 ls", "f45": "i386 ls", "f46": "choom ls", "f47": "uclampset ls", "f48": "unlink ls", "f49": "xvfb-run ls", "f50": "dbus-run-session ls", "f51": "typeset -f", "f52": "zmv ls", "f53": "zftp ls", "f54": "zcurses ls", "f55": "zpty ls", "f56": "zf_mv ls", "f57": "zf_ln ls", "f58": "zf_chmod ls", "f59": "zf_mkdir ls", "f60": "zf_rmdir ls", "f61": "zf_chown ls", "f62": "zf_sync ls", "f63": "sysseek ls", "f64": "syserror ls", "f65": "zformat ls", "f66": "zutil ls", "f67": "zprof ls", "f68": "zselect", "f69": "zsystem ls", "f70": "mapfile", "f71": "zcat ls", "f72": "comparguments x", "f73": "echotc x", "f74": "echoti x", "f75": "log", "f76": "private x", "f77": "integer x", "f78": "float x", "f79": "foreground x", "f80": "getln x", "f81": "pcre_compile x", "f82": "strftime x", "f83": "zdelattr x", "f84": "zgetattr x", "f85": "bindkey x", "f86": "chdir sub", "f87": "vared", "f88": "chgrp x", "f89": "zsocket", "f90": "r x",
}
write_print("prnthird", "Refused shell commands in print mode: loops, quotes, paths, words.", P6)

P7 = {"m1": "touch b c; mv -f b d", "m2": "mv -f a.txt b", "m3": "mv a.txt b", "m4": "mv -- b c", "m5": "cp -f c d", "m6": "cp -- c d", "m7": "cp c d", "m8": "mv -n c sub", "m9": "mv -t sub d", "m10": "rm -f sub/d", "m11": "mkdir -p e/f", "m12": "rmdir -p e/f", "m13": "touch -c g", "m14": "touch g", "m15": "ln -s a b", "m16": "chmod +x c", "m17": "mv -T c h", "m18": "rm --foo c"}
write_print("prnflagrule", "File commands with options under rules on the command.", P7, ["--permission-mode", "default", "--allowedTools", "Bash(mv:*),Bash(cp:*),Bash(rm:*),Bash(rmdir:*),Bash(mkdir:*),Bash(touch:*),Bash(ln:*),Bash(chmod:*)"])
write_print("prnflagedit", "File commands with options in acceptEdits.", P7, ["--permission-mode", "acceptEdits"])

D = "$(cat <<'EOF'\nFix a\n\n# b's \"x\" `y` $z\nEOF\n)"
P8 = {"n1": f'git commit -m "{D}"', "n2": f'git add a.txt && git commit -m "{D}"', "n3": f'echo "{D}"', "n4": 'git commit -m "$(cat <<EOF\na\nEOF\n)"', "n5": "git commit -m \"$(cat <<'EOF'\na\nEOF\necho b)\"", "n6": f'git commit -m "x {D}"', "n7": f'touch "{D}"', "n8": "git commit -m \"$(cat <<-'EOF'\n\ta\n\tEOF\n)\"", "n9": f'gh pr create --title x --body "{D}"', "n10": "git commit -m \"$(cat <<'EOF'\na\nEOF)\"",
      "o1": "set -e; touch x", "o2": "A=$(touch x)", "o3": "for i in a; do ls; done | cat", "o4": "jq 'env' a.json", "o5": "jq '$ENV.A' a.json", "o6": "jq .env a.json", "o7": "A=$(date) touch x", "o8": 'touch "d/$(x)"', "o9": 'python3 "d/$(x)"', "o10": 'git commit -m "a $(date) b"', "o11": "for i in a; do ls; done | touch y", "o12": "while true; do ls; done | touch y", "o13": "ls | for i in a; do ls; done", "o14": "if ls; then ls; fi | cat", "o15": "echo a; touch x; touch y", "o16": "touch /var/tmp/x; touch y", "o17": "touch *.x; touch y", "o18": "touch $HOME/x", "o19": 'touch "$HOME/x"', "o20": "touch '$HOME/x'"}
ps6 = {}
for part in range(4):
    s = S("120x50", True)
    s.ask("rd", R("a.txt"), settle=900)
    for k in list(P8)[part::4]:
        s.ask(k, B(P8[k]), settle=900)
        s.key("Escape").key("Escape").key("C-u")
    ps6[f"p{part}-120"] = s
write("scrperm6", "Permission prompts: commit messages, operations.", ps6, files={"a.txt": lines(41), "sub/x": "x\n"}, args=["--permission-mode", "default"])
write_print("prnfourth", "Refused shell commands in print mode: commit messages, operations.", P8)

P9 = dict(P8)
P9.update({"r1": 'git commit -m "a $(touch z) b"', "r2": 'git commit -m "a $(rm -f z) b"', "r3": 'git commit -m "a/$(whoami)"', "r4": 'python3 -c "print(1) # $(date)"', "r5": 'touch "d-$(date)"', "r6": 'git commit -m "a $(git add a.txt) b"', "r7": "git commit -m \"a `date` b\"", "r8": 'git commit -m "a b" && git add a.txt', "r9": 'A="a $(date)" git commit -m x', "r10": 'python3 "$(cat <<\'EOF\'\nx.py\nEOF\n)"', "r11": 'git commit -m "a $(cat /etc/hostname) b"', "r12": 'git commit -m "a $(cat a.txt) b"', "r13": 'git commit -m "a $(ls | wc -l) b"', "r14": 'git commit -F "$(cat <<\'EOF\'\n/etc/passwd\nEOF\n)"', "r15": 'A=$(date); git commit -m x', "r16": 'if true; then git commit -m x; fi', "r17": 'for i in a b; do git commit -m x; done', "r18": 'while false; do git commit -m x; done', "r19": 'if true; then git tag x; fi', "r20": '[ -f a.txt ] && git commit -m x', "r21": '[[ -f a.txt ]] && git commit -m x', "r22": '! git commit -m x', "r23": 'nohup git commit -m x', "r24": 'time git commit -m x', "r25": 'for i in a; do git commit -m x > y; done', "r26": 'python3 -c "print(1)" "$((1+1)) a"', "r27": "python3 - <<'EOF'\nprint(1)\nEOF", "r28": "python3 - <<'EOF' | cat\nprint(1)\nEOF", "r29": 'A=1; git commit -m "$A"', "r30": 'git commit -m "$HOME"'})
write_print("prnfifth", "Shell commands under rules in print mode.", P9, ["--permission-mode", "default", "--allowedTools", "Bash(git commit:*),Bash(git add:*),Bash(gh pr:*),Bash(python3:*),Bash(touch:*)"])
