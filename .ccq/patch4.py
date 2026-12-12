p='docs/tui/research/requirements.md'
s=open(p).read()
def rep(a,b):
    global s
    assert s.count(a)==1, a
    s=s.replace(a,b)
rep("| COMP | 8/2/0 | 10/0/0 | 5/1/0 | 7/0/2 | 30/3/2 | 35 |","| COMP | 8/2/0 | 10/0/0 | 5/2/0 | 7/1/2 | 30/5/2 | 37 |")
rep("| KEY | 3/0/0 | 6/0/0 | 4/2/0 | — | 13/2/0 | 15 |","| KEY | 3/0/0 | 6/0/0 | 5/2/0 | — | 14/2/0 | 16 |")
rep("| **All** | **53/27/0** (80) | **111/58/0** (169) | **59/38/0** (97) | **32/18/20** (70) | **255/141/20** | **416** |","| **All** | **53/27/0** (80) | **111/58/0** (169) | **60/39/0** (99) | **32/19/20** (71) | **256/143/20** | **419** |")
rep("- Requirements: **416** in 20 areas (401 area rows + 15 stance rows).","- Requirements: **419** in 20 areas (404 area rows + 15 stance rows).")
rep("121 rows carry a starred (assigned) priority.","124 rows carry a starred (assigned) priority.")
rep("- Evidence class: observed 241, documented 107, inferred 16, unverified-claim 3, sxh-design 41.","- Evidence class: observed 241, documented 107, inferred 16, unverified-claim 3, sxh-design 41, binary 11.")
rep("- Side: TUI 128, daemon 69, both 177, CLI 15, — 19 (`—` = n.a.).","- Side: TUI 130, daemon 69, both 178, CLI 15, — 19 (`—` = n.a.).")
open(p,'w').write(s)
