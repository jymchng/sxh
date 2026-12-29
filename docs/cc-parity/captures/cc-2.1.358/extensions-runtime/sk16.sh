. $T/cases/fix.sh
d=$W/$D/skills/d06; mkdir -p $d; printf -- '---\nname: %s\ndescription: Display %s\n---\nBODY %s\n' "tab	name" 6 6 > $d/SKILL.md
d=$W/$D/skills/d07; mkdir -p $d; printf -- '---\nname: %s\ndescription: Display %s\n---\nBODY %s\n' "with space" 7 7 > $d/SKILL.md
d=$W/$D/skills/d08; mkdir -p $d; printf -- '---\nname: bi\xe2\x80\xaedi\ndescription: Display 8\n---\nBODY 8\n' > $d/SKILL.md
d=$W/$D/skills/d09; mkdir -p $d; printf -- '---\nname: zw\xe2\x80\x8bsp\ndescription: Display 9\n---\nBODY 9\n' > $d/SKILL.md
d=$W/$D/skills/d05; mkdir -p $d; printf -- '---\nname: an<gle>\ndescription: Display 5\n---\nBODY 5\n' > $d/SKILL.md
$P -p 'hi there' --output-format stream-json --verbose </dev/null | head -1 | python3 -c "
import json,sys
d=json.loads(sys.stdin.readline())
for k in ('slash_commands','skills'): print(k, json.dumps([x for x in d.get(k) if x.startswith('d0')]))"
$P -p '/d06' --output-format text </dev/null 2>&1 | head -3
python3 $T/sysp.py $LOG 2>/dev/null | grep -n 'd0[5-9]' | head
grep -o '\- d0[5-9][^\\]*' $LOG | sort -u | head
