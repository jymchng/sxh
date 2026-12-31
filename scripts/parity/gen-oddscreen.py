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
