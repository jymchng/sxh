. $T/cases/fix.sh
w() { mkdir -p "$(dirname "$1")"; printf -- "$2" > "$1"; }
w $CFG/output-styles/terse.md '---\nname: Terse\ndescription: Few words\n---\nTERSE-BODY be brief.\n'
w $CFG/output-styles/nofm.md 'NOFM-BODY plain file.\n'
w $CFG/output-styles/clash.md '---\nname: Clash\ndescription: user clash\n---\nUSER-CLASH-BODY\n'
w $CFG/output-styles/broken.md '---\nname: [unclosed\ndescription: x\n  bad: : :\n---\nBROKEN-BODY\n'
w $CFG/output-styles/sub/nested.md '---\nname: Nested\ndescription: in a folder\n---\nNESTED-BODY\n'
w $CFG/output-styles/keep.md '---\nname: Keep\ndescription: keeps coding\nkeep-coding-instructions: true\n---\nKEEP-BODY\n'
w $CFG/output-styles/nodesc.md '---\nname: No Desc\n---\nNODESC-BODY\n'
w $CFG/output-styles/notmd.txt 'NOTMD-BODY\n'
w $W/$D/output-styles/proj.md '---\nname: Proj\ndescription: project style\n---\nPROJ-BODY\n'
w $W/$D/output-styles/clash.md '---\nname: Clash\ndescription: project clash\n---\nPROJECT-CLASH-BODY\n'
w $W/$D/output-styles/default.md '---\nname: default\ndescription: shadow\n---\nSHADOW-DEFAULT-BODY\n'
w $CFG/output-styles/empty.md ""
for S in empty Terse terse nofm Clash clash broken Nested nested sub:nested Keep "No Desc" nodesc notmd Proj proj default Explanatory explanatory Learning nosuch; do
  printf '{"outputStyle":"%s"}\n' "$S" > $CFG/settings.json; sleep 2
  echo "\$ style=$S"
  $P -p "hi style [$S]" --output-format stream-json --verbose </dev/null 2>&1 | python3 -c "
import json,sys
for line in sys.stdin:
    try: d=json.loads(line)
    except Exception: print(line.rstrip()[:300]); continue
    if d.get('type')=='system' and d.get('subtype')=='init': print('init output_style', json.dumps(d.get('output_style')))
    elif d.get('type')=='result': print('result', json.dumps(d.get('result'))[:200])
"
done
echo '{}' > $CFG/settings.json
echo "\$ flag"; $P -p "hi style [flag]" --settings '{"outputStyle":"Terse"}' </dev/null 2>&1 | cut -c1-200
