. fix.sh; mkfix
M=$W/mk
mkp() { mkdir -p $M/plugins/$1/.claude-plugin; printf '%s' "$2" > $M/plugins/$1/.claude-plugin/plugin.json; }
mkp delta '{"name":"delta","version":"1.0.0","dependencies":["alpha","zeta"]}'
mkp epsilon '{"name":"epsilon","version":"1.0.0","dependencies":[{"name":"alpha","version":"^9.0.0"}]}'
mkp zeta '{"name":"zeta","version":"1.0.0"}'
python3 - <<P
import json
p='$M/.claude-plugin/marketplace.json'; d=json.load(open(p))
for n in ['delta','epsilon','zeta']: d['plugins'].append({'name':n,'source':'./plugins/'+n})
json.dump(d,open(p,'w'))
P
r plugin marketplace add ./mk
r plugin install delta@localmk
r plugin install epsilon
r plugin disable alpha -s project
r plugin list
r plugin list --json
r plugin uninstall zeta
r plugin uninstall alpha --json
r plugin list
r plugin list --json
r plugin install v10x
