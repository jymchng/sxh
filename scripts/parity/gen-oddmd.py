#!/usr/bin/env python3
"""Markdown snippets, one an answer, for the rows Claude Code draws (OWN-139).

    gen-oddmd.py <folder>            # writes scrmd2.json (scenario) and snippets.json
    gen-oddmd.py <folder> <runs>     # collects <runs>/claude-code into
                                     # internal/tui/transcript/testdata/md358.json
"""
import json, os, re, sys

F = "```"
B = {"P": "para", "L": "- it\n- em", "O": "1. on\n2. tw", "F": F + "\ncode\n" + F, "T": "|a|b|\n|-|-|\n|1|2|",
     "Q": "> quo", "H": "## head", "R": "***", "X": "<div>\nx\n</div>"}
SN = {}
for a in B:
    for b in B:
        SN[f"n{a}{b}"] = B[a] + "\n" + B[b] + "\n\nend"
        SN[f"b{a}{b}"] = B[a] + "\n\n" + B[b] + "\nend"
ind = lambda s, n: "\n".join((" " * n + l) if l else l for l in s.split("\n"))
for a in "PLOFTQHRX":
    SN[f"i{a}"] = "- item\n" + ind(B[a], 2) + "\n- next"
    SN[f"j{a}"] = "- item\n\n" + ind(B[a], 2) + "\n\n  tail\n- next"
    SN[f"k{a}"] = "1. " + ind(B[a], 3).lstrip() + "\n2. next\n\nend"
    SN[f"q{a}"] = "> " + B[a].replace("\n", "\n> ") + "\n> \n> tail\n\nend"
    SN[f"z{a}"] = "- a\n  - b\n\n" + ind(B[a], 4) + "\n  - c\n- d"
SN.update({
 "blank3": "a\n\n\n\nb\n\n\n- c\n\n\n- d\n\n\n\n## h\n\n\n\ne", "h1p": "# One\ntext\n# Two\n\ntext\n### Three", "hh": "# A\n## B\n### C\ntext",
 "hend": "text\n## Head", "loose2": "- a\n\n- b\n\n  para\n\n- c\n\nend", "loosenest": "- a\n\n  - b\n\n  - c\n\n- d",
 "star": "* a\n* b\n\n+ c\n- d", "deep": "- 1\n  - 2\n    - 3\n      - 4\n        - 5\n          1. six\n             1. sev",
 "deepnum": "1. a\n   1. b\n      1. c\n         1. d\n            1. e", "num3": "3. c\n7. d\n1. e", "numz": "1. a\n   26. z\n   27. zz\n      0. zero\n      1. one",
 "wrapli": "- " + "word " * 50 + "\n  - " + "word " * 50 + "\n    1. " + "word " * 40, "wrapnum": "10. " + "word " * 40 + "\n11. " + "x" * 150,
 "wrapq": "> " + "word " * 50 + "\n> > " + "word " * 45, "wrapcode": F + "\n" + "word " * 50 + "\n    " + "x" * 200 + "\n" + F,
 "wraph": "## " + "word " * 40, "wrapq2": "> - " + "word " * 50, "licont": "- one\ntwo\n  three\n\n   four",
 "ent": "&copy; &amp; &#39; &#x27; `&amp;` &nosuch; [a&amp;b](http://x.com/?a=1&amp;b=2)", "esc": r"\*a\* \# \1 \\ \` \| \[x\] C:\new\table \<b>",
 "lead1": " one lead\n  two lead\n   three", "lead4": "    four lead", "lead2nl": "\n\n   three lead", "para3": "para\n     deep\n\ttab\nx",
 "trail": "a  \nb\\\nc   \n\nd", "tabs": "a\tb\n\n-\tc\n\n1.\td\n\n>\te", "codetab": F + "\n\ta\n\t\tb\nc\td\n" + F, "incode": "    a\n\n    b\n\nc",
 "codeblank": F + "\n\na\n\n\nb\n\n" + F + "\nafter", "codeempty": "a\n\n" + F + "\n" + F + "\n\nb", "codeli": "- a\n\n  " + F + "\n  x\n    y\n  " + F + "\n\n  b\n- c",
 "codelang": F + "js title=x {1}\nlet a\n" + F, "codeunk": F + "nosuch\nx\n" + F, "tilde": "~~~\na\n" + F + "\n~~~\nb", "codeq": "> " + F + "\n> a\n>\n> b\n> " + F + "\n> c",
 "fence2": F + "a" + F + "\nx", "strike": "~~a~~ ~b~ ~~ c ~~ H~2~O a~b~c", "em": "*a* _b_ **c** __d__ ***e*** _a_b *a*b **a**b a*b*c 2 * 3 * 4 * *x* **", "em2": "**a: **b **c:**d **\"e\"**f *a\nb* **c\nd**",
 "emun": "**un closed *it* x", "emun2": "*un **bo** x", "emopen": "**a `b` c** `d` **e", "emcjk": "これは**強調**です。**「引用」**を**注意：**次", "bt": "``a`b`` ` c ` `` ` `` `d\ne` `un",
 "img": "![alt](http://i.com/a.png) ![](http://i.com/b.png) ![x](rel.png \"t\") [![b](http://i/c.png)](http://l.com)",
 "lnk": "[a](http://e.com) [b](<http://e.com/x y>) [c](http://e.com 't') [**d** `e`](http://f.com) [http://g.com](http://g.com) [http://g.com](http://h.com) [](http://i.com) [j]() [k](#k) [m](mailto:a@b.c) [a@b.c](mailto:a@b.c)",
 "auto": "http://a.com. (http://b.com) http://c.com/d_e_f, https://e.com/(x) <http://f.com> www.g.com, me@h.org <i@j.k> ftp://l.m http://localhost:80 git@github.com:a/b.git", "issue": "see foo/bar#12 and #13 and a/b@c",
 "ref": "[a][r] [r] [z]\n\n[r]: http://ref.com 'T'", "foot": "x[^1] y\n\n[^1]: note\n", "html1": "<b>x</b> <br/> <i>y\nz</i>", "html2": "<p>para</p>\ntext\n\n<!-- c -->\ntext", "html3": "text <span\nclass=x>y</span>\n<details>\n<summary>s</summary>\n\n- a\n\n</details>",
 "xmlish": "<foo>bar</foo>\n\n<Foo bar={1} />\n\na < b > c <- d", "hr3": "a\n\n---\n\nb\n\n* * *\nc\n___\nd", "setext": "a\nb\n===\nc\n---\nd",
 "t1": "| a |\n|---|", "tcode": "|a|b|\n|-|-|\n|`x|y`|z|", "tesc": "|a|b|\n|-|-|\n|x\\|y|z|", "tshort": "|a|b|\n|-|-|\n|x|\n|y|z|w|", "tafter": "|a|b|\n|-|-|\n|x|y|\nafter", "talign": "|a|b|c|\n|:--|:-:|--:|\n|1|2|3|\n|1111|2222|3333|",
 "tcjk": "|日本|🎉|\n|-|-|\n|a|b|", "tempty": "|a|b|\n|-|-|\n||y|\n|x||", "tnolead": "a|b\n-|-\n1|2", "tspace": "| a | b |\n| - | - |\n| 1 | 2 |", "tmis": "|a|b|\n|-|\n|1|2|", "tpara": "para\n|a|b|\n|-|-|\n|1|2|", "tfmt": "|**a**|`b`|\n|-|-|\n|*c* d|[e](http://f.com)|",
 "tq": "> |a|b|\n> |:-:|--:|\n> |longer cell|2|\n> |x|", "tli2": "- x\n\n  |a|b|\n  |-|-|\n  |1|2|\n\n- y", "tlead": "  |a|b|\n  |-|-|\n  |1|2|", "talign2": "|:a|b|\n|:-:|:-|\n|1|2|", "tpipe": "|a|b|\n|-|-|\n|1|2|\n|",
 "task": "- [ ] a\n- [x] b\n- [X] c\n1. [ ] d\n* [x]\n- [y] e\n- [ ]f", "emptyli": "-\n- a\n-\n\nb\n\n1.\n2. x", "limix": "- a\n1. b\n- c\n\n* d\n* e\n- f", "paren": "1) a\n2) b\n\n3. c",
 "year": "1986. A year\n\nIn\n1986. B", "dash": "a - b -- c --- d … \"q\" 'r'", "colon": ":smile: :+1: ==m== ^s^ $a_b$ $$c*d*e$$ \\(x_1 y_1\\)",
 "ctl2": "a\x07b\x08c\x0bd\x0ce\x7ff\u0085g\u200eh\ufeffi\u2028j", "crlf": "a\r\nb\r\n\r\n- c\r\n- d\r\n", "cr": "a\rb", "nbsp": "\u00a0lead\n\n\u3000wide", "sp": "a    b     c",
 "wraplong": "see " + "/very/long/path" * 12 + " end", "wrapsp": "a" * 114 + "   b c", "wrapcjk": "漢字" * 28 + "abc def " + "漢字" * 10, "wrapem": "👨‍👩‍👧" * 60, "wrapemoji": "🇩🇪" * 60,
 "wraplink": "word " * 20 + "[a long link text here](http://example.com/a/long/path) tail", "wrapbold": "word " * 21 + "**bold words that wrap** `code words that wrap here`",
 "sysrem": "a\n<system-reminder>\nx\n</system-reminder>\nb", "ctx": "<commentary>x</commentary>\ny", "liq": "- a\n\n> q\n\n- b", "lih": "- # H\n- ## I\n  text\n- b", "liend": "- a\n- b\ntext\n\n- c", "qblank": "> a\n\n> b\n>\n> c", "qlazy": "> a\nb\n\nc", "qh": "> # h\n> t\n> ***\n> u",
})

# Second set: the fast path of texts without Markdown, containers in containers.
SN.update({
 "f_esc": r"a\.b \! c\)", "f_url": "see http://a.com/x and www.b.com", "f_plus": "+ a\n+ b", "f_paren": "1) a\n2) b", "f_num": "1. a\n2. b", "f_num2": "x\n2. b", "f_num0": "     1. a", "f_eq": "a\n===", "f_br": "a  \nb\\\nc", "f_i4": "    a\n    b",
 "f_i4u": "    a_b", "f_i4s": "    a *b* c", "f_i4p": "x\n    a *b* c", "f_lt": "    <b> c", "f_gt": "    a > c", "f_amp": "    a & c ! ( ) [", "f_tilde": "    a ~ c", "f_dash": "    a - c", "f_pipe": "    a | c", "f_hash": "    a # c", "f_eqs": "    a = c + d", "f_bt": "    a ` c",
 "f_num4": "    a 1. c", "f_num5": "    1. c", "f_num6": "a\n    1. c", "f_mail": "mail me@h.org now", "f_htm": "<div>a</div>", "f_long": "a " * 260 + "*b*", "f_long2": "word word\n" * 60 + "*b*\n- c",
 "m_10": "10. a\n    - b\n\n    p\n11. c", "m_star2": "-   a\n    - b\n\n    p", "m_sp": "-    a\n-     b", "m_li1sp": " - a\n - b\n   - c", "m_li3": "   - a\n   - b", "m_lazyn": "- a\n - b\n  - c\n   - d", "m_four": "- a\n    - b\n        - c", "m_num2": "1. a\n  - b\n  - c\n2. d", "m_num2b": "1. a\n  b\n2. c",
 "m_brk": "- a\n\n\n  b\n\n\n\n  c\n- d", "m_brk2": "- a\n\n\n- b\n\n\n\nend", "m_brk3": "1. a\n\n\n2. b\n\ntext\n\n\n\ntext", "m_code3": "- a\n\n  ```\n  x\n  ```\n\n\n- b", "m_html3": "<div>\nx\n</div>\n\n\n\na", "m_html4": "<b>x</b>\n\n\na\n<!-- c\n\nd -->\n\n\nb", "m_h3": "# a\n\n\n\nb\n## c", "m_hr3": "a\n\n***\n\n\nb",
 "m_ql": "> - a\n>   > b\n>\n>   |a|b|\n>   |-|-|\n>   |1|2|\n>\n>   ```\n>   x\n>   ```\n> end", "m_lq": "- > a\n  > b\n- c\n  > - d\n  >   - e\n\n  > f", "m_qt": "> |a|b|\n> |-|-|\n> |1|2|\n> # h", "m_qq": "> a\n>> b\n> c\n\nend", "m_qc": "> a\n>     code\n>\n>     code2", "m_qn": ">a\n>\n>\n>\n>b", "m_qe": ">\n> a\n>",
 "m_lh": "- a\n  # h\n  b\n\n  ## i\n- c", "m_lt": "- a\n  - b\n    |a|b|\n    |-|-|\n    |1|2|\n  - c\n\nend", "m_lt2": "- a\n\n  |a|b|\n  |-|-|\n  |1|2|", "m_lt3": "1. a\n   |a|b|\n   |-|-|\n   |1|2|\n   tail\n\ntext", "m_lhr": "- a\n  ***\n  b", "m_lcode2": "- a\n  - b\n    ```go\n    x := 1\n      y\n    ```\n    after\n- c", "m_licode": "- a\n\n      code\n\n  b", "m_liimg": "- ![a](http://b.com/c)\n- [ ] `x` *y*\n- **k**: v\n  more *z*",
 "m_task2": "- [ ] a\n\n  b\n- [x] c\n  - [ ] d\n1. [x] e\n\n- [ ]\n- [ ] ```\n  x\n  ```", "m_lifence": "- ```sh\n  ls\n  ```\n- b", "m_lilist": "- - a\n  - b\n- 1. c", "m_lempty": "-\n  a\n-   \n  b\n*\n\n  c",
 "t_wide": "|a|b|\n|-|-|\n|" + "word " * 30 + "|x|", "t_li": "- x\n\n  |a|b|\n  |-|-|\n  |" + "word " * 30 + "|x|\n- y", "t_q": "> |a|b|\n> |-|-|\n> |" + "word " * 30 + "|x|", "t_long": "|a|b|\n|-|-|\n|1|2|3|\n\nz", "t_hdr": "|a|b|c|\n|-|-|\n|1|2|", "t_hdr2": "|a|b|\n|-|-|-|\n|1|2|", "t_two": "|a|b|\n|-|-|\n|1|2|\n\n|a|b|\n|-|-|\n|1|2|", "t_br": "|a|b|\n|-|-|\n|1<br>2|2<br/>3|", "t_end": "|a|b|\n|-|-|\n|1|2|\n- x\n\n|a|b|\n|-|-|\n|1|2|\n# h", "t_code": "|a|b|\n|-|-|\n|`x\\|y`|z|", "t_qp": "> a\n>\n> |a|b|\n> |-|-|\n> |`c`|**d**|\n> |[l](http://a.com)|é日|", "t_sep": "| a | b |\n|:--------|---|\n| 1 | 2 | \n", "t_lone": "|a|\n|-|\n|x|\n|y|z|", "t_esc2": "|a|b|\n|-|-|\n|x \\| y|", "t_spc": "a | b\n--- | ---\n1 | 2 | \n", "t_code2": "|a|b|\n|-|-|\n|`x|y`|",
 "e_1": "*a*b*c* **a*b**c* ***a** b* ***a* b**", "e_2": "__a__b__ _a_ _b_c_ __init__ and __name__.py snake__case", "e_3": "**a**\n**b**  \n**c** : **d**:**e**", "e_4": "*a\n\nb* **c\n- d**", "e_5": "** a** **a ** * a* *a *", "e_6": "**A.**B **(x)**y **x)**y z**(x)** 5*3*2 a**b", "e_7": "中**文**字 **中文。**中 中**（文）**a **a**中 한**글.**은 **ab)**中", "e_8": "****a**** *****b***** **** x ****", "e_9": "[a *b](http://c.com) d* `a*` b* **`c`: d** ***`e`***f", "e_10": "\\**a** \\*b* *\\*c* **d\\**",
 "l_1": "[a](http://e.com/(b)) [c](<d>) [e] (f) [g](h i) [j](k 'l' ) [m](n \"o\\\"p\")", "l_2": "[a\nb](http://c.com) [d]( http://e.com ) ![f][g] [h](file:///etc/x) [i](javascript:1) [j](/a/b.go:12) [k](../x.md)", "l_3": "[**http://a.com**](http://a.com) [`x`](x) [a](http://a) [http://a.com/](http://a.com) [tel](tel:1)", "l_4": "[](<>) [ ](http://a.com) [a]() ![](x) ![]() ![a]()", "l_5": "http://a.com/b*c*d http://a.com/**x** **http://b.com** *http://c.com* `http://d.com` (http://e.com/f_(g)) http://h.com?a&amp;b http://i.com/&copy; HTTP://J.COM https:// http://k", "l_6": "x@y a.b@c.de. www.a www.a.b/c). \"http://q.com\" 'http://r.com' <http://s.com>. http://t.com... http://u.com/;, ~http://v.com",
 "h_1": "#\n##  \n# # a\n#a\n #  b  ##  \n### c #d#\n#\tt", "h_2": "a\n=\nb\n-\nc\n - - -\nd\n--", "h_3": "- a\n---\n- b\n===", "h_4": "```\na\n\n# b", "h_5": "``` a\nb ```\nc\n```", "h_6": "  ```\n  a\n b\n    c\n  ```\nd", "h_7": "````\n```\nx\n```\n````\n~~~~\ny\n~~~\n~~~~", "h_8": "a\n```\nb\n```c\nd", "h_9": "```\nx\n```   \n\n\n\ny",
 "x_1": "a\n\n    code\n  \n      more\n\n\nb", "x_2": "a\n<div>\nb\n</div> c\n\nd", "x_3": "<br>\na\n\n<b>\n\n- x\n</b>\n- y", "x_4": "<script>\na\n\nb\n</script> c\nd", "x_5": "</div>\na\n<?php\n\nx ?>\nb", "x_6": "  \n  a  \n  \n  b", "x_7": "a\u2003b\u00adc\u200cd\u2060e\u2066f\u2069 \ufffd \ue000 \U000e0041x \u0301y", "x_8": "[ ] a\n[x] b\n\n* * a\n\n1.a\n1.\ta\n12345678901. b", "x_9": "a\n---\n---\nb\n***\n- - a", "x_10": "- a\n    b\n\n\tc\n\t- d\n- \te",
})

# Third set: how lists end, and links where hyperlinks are known to work.
SN.update({
 "u_1": "- a\n- # h\n\nend", "u_2": "- a\n  - # h\n- b\n\nend", "u_3": "- a\n  - b\n    |a|b|\n    |-|-|\n    |1|2|\n- c\n\nend", "u_4": "> - # h\n>\n> end", "u_5": "> |a|\n> |-|\n> |1|\n\nend", "u_6": "- a\n  - # h\n\n  p\n- b", "u_7": "- a\n- ```\n  x\n\n  ```\nend", "u_8": "- > # h\n- b", "u_9": "> # h\n\nend\n\n- > a\n\nend",
 "u_f1": "a\\.b http://x.com", "u_f2": "a\\.b @c", "u_f3": "a\\.b & c", "u_f4": "a\\.b\n\nc", "u_f5": "a\\.b\n= c", "u_f6": "a\\.b (c) c@d.e", "u_f7": "a\\.b 1. c", "u_f8": "a\\.b\n1.c", "u_f9": "a\\.b + c", "u_g1": "a\\.b ! c", "u_g2": "a\\.b ] c", "u_g3": "a\\.b\n 1. c", "u_g4": "a\\.b ftp://c.d", "u_g5": "a\\.b\n \nc", "u_g6": "a\\.b $c$ {d} 'e'", "u_g7": "a\\.b\n  + c",
})
SN.update({
 "w_1": "[e.com](http://e.com) [e.com](http://e.com/) [e.com](https://e.com) [www.e.com](https://e.com) [e.com/x](https://e.com/x) [E.com](http://e.com) [e.com](ftp://e.com) [**e.com**](http://e.com)",
 "w_2": "[x.md](./x.md) [x.md](../x.md) [x.md](x.md) [a.go](/b/a.go) [b/a.go](/b/a.go) [/b/a.go](/b/a.go) [a.go](file:///b/a.go) [/b/a.go](file:///b/a.go) [a.go](b/a.go) [a.go:12](b/a.go#L12) [b/a.go:12](b/a.go:12)",
 "w_3": "[http://e.com](https://e.com) [https://e.com/a](https://e.com/a/) [e.com](http://e.com 't') [mailto:a@b.c](mailto:a@b.c) [a%20b](http://a%20b) [e.com.](http://e.com)",
 "w_c1": "```Go\nx := 1\n```\n\n```go {.n}\nx := 1\n```\n\n```js,foo\nlet a\n```\n\n```  python  \ndef f(): pass\n```\n\n```TypeScript\nlet a = 1\n```\n\n```c++\nint a;\n```\n\n```golang\nvar x int\n```\n\n```text\nplain\n```\n\n```console\n$ ls\n```",
 "w_q1": "> " + "word " * 19 + "x", "w_q2": "> " + "word " * 20, "w_q3": "word " * 60, "w_q4": "- " + "word " * 60, "w_q5": "> " + "word " * 60, "w_q6": "word " * 60 + "**b**", "w_q7": "> " + "abcd efg " * 30,
})
SN.update({
 "n_1": "a&nbsp;b", "n_2": "a&nbsp;b **c&nbsp;d** `e&nbsp;f` &NBSP; &#160; &nbsp c &ensp; &zwnj; &shy; &thinsp; &emsp;|", "n_3": "```\na&nbsp;b\n```\n\nx",
 "n_4": "|a&nbsp;b|c|\n|-|-|\n|&nbsp;|d&nbsp;&nbsp;e|", "n_5": "# h&nbsp;h\n\n> q&nbsp;q\n\n- &nbsp;i\n\n[l&nbsp;l](http://a.b/&nbsp;c)", "n_6": "<div>&nbsp;x</div>\n\n&nbsp;\n\n&nbsp;&nbsp;y", "n_7": "a&amp;nbsp;b \\&nbsp;c",
})
for n in ("l_1", "l_2", "l_3", "l_4", "l_5", "l_6", "lnk", "img", "auto", "issue", "tfmt", "t_qp", "f_url", "wraplink"):
    SN["osc_" + n] = SN[n]

if len(sys.argv) == 2:
    out = sys.argv[1]
    os.makedirs(out, exist_ok=True)
    names, per, vs = [n for n in SN if not n.startswith("osc_")], 28, []
    names += [None] * (-len(names) % per) + [n for n in SN if n.startswith("osc_")]
    for v in range(0, len(names), per):
        part = [n for n in names[v:v + per] if n]
        tui = [{"preset": "start"}, {"size": "100x70"}, {"since": 12}]
        rules = []
        for i, n in enumerate(part):
            rules.append({"name": n, "match": {"step": i, "tools": True}, "reply": {"content": [{"type": "text", "text": SN[n]}]}})
            tui += [{"type": f"case {n}!"}, {"key": "Enter"}, {"wait": f"case {n}![^❯]*✻", "timeout": 8}, {"settle": 500, "timeout": 5}, {"capture": n, "colours": True}]
        vs.append({"name": f"v{v//per:02}", "script": {"rules": rules}, "tui": tui,
                   **({"env": {"FORCE_HYPERLINK": "1"}} if part[0].startswith("osc_") else {})})
    json.dump({"name": "scrmd2", "description": "Markdown snippets.", "prompt": "go", "modes": ["tui"], "ci": False, "script": {"rules": []},
               "variants": vs, "timeout": 400}, open(os.path.join(out, "scrmd2.json"), "w"), indent=1)
    print(len(names), "snippets,", len(vs), "runs")
else:
    rows = {}
    sg = re.compile(r"\x1b\[[0-9;]*m|\x1b\]8;.*?\x1b\\")
    base = os.path.join(sys.argv[2], sys.argv[3] if len(sys.argv) > 3 else "claude-code")
    for r in sorted(os.listdir(base)):
        if not r.startswith("scrmd2"): continue
        for n, s in json.load(open(os.path.join(base, r, "result.json")))["screens"].items():
            if n not in SN: continue
            ls = s.split("\n"); pl = [sg.sub("", l).rstrip() for l in ls]
            i = [k for k, l in enumerate(pl) if l.startswith(f"❯ case {n}!")]
            if not i: print("lost", n); continue
            got = []
            for l in pl[i[-1] + 1:]:
                if re.match(r"✻ .* for ", l) or l.startswith("────"): break
                got.append(l)
            while got and not got[-1]: got.pop()
            while got and not got[0]: got.pop(0)
            rows[n] = {"src": SN[n], "rows": got, **({"links": True} if n.startswith("osc_") else {})}
    dst = "internal/tui/transcript/testdata/md358.json" if len(sys.argv) == 3 else sys.argv[4]
    json.dump(rows, open(dst, "w"), indent=1, ensure_ascii=False, sort_keys=True)
    print(len(rows), "of", len(SN), "written to", dst)
