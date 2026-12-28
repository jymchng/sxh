. fix.sh; mkfix
M=$W/mk
mkp() { mkdir -p $M/plugins/$1/.claude-plugin; printf '%s' "$2" > $M/plugins/$1/.claude-plugin/plugin.json; }
mkp delta '{"name":"delta","version":"1.0.0","dependencies":["alpha","zeta"]}'
mkp epsilon '{"name":"epsilon","version":"1.0.0","dependencies":["alpha"]}'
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
r plugin disable alpha
r plugin disable alpha --json
r plugin disable delta
r plugin disable epsilon
r plugin disable alpha
r plugin disable zeta
r plugin enable delta
r plugin enable delta --json
r plugin disable delta
r plugin disable alpha
r plugin enable epsilon
sed -i 's/1.2.3/1.4.0/' $M/plugins/alpha/.claude-plugin/plugin.json
r plugin update alpha@localmk --json
r plugin update alpha@nomk
r plugin update nope@localmk
r plugin update nope@nomk
r plugin uninstall alpha
r plugin uninstall alpha@nomk
r plugin uninstall zeta --json
r plugin list --json
r plugin prune --dry-run
f $CFG/plugins/installed_plugins.json
