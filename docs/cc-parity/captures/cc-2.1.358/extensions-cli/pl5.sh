. fix.sh; mkfix
M=$W/mk
mkp() { mkdir -p $M/plugins/$1/.claude-plugin; printf '%s' "$2" > $M/plugins/$1/.claude-plugin/plugin.json; }
mkp v1 '{"name":"v1","version":5}'
mkp v2 '{"version":"1.0.0"}'
mkp v3 '{"name":"other","version":"1.0.0"}'
mkp v4 '{"name":"v4","hooks":"./nohooks.json","commands":["./nope.md"],"agents":"./noagents"}'
mkp v5 '{"name":"v5","unknownKey":true,"author":"str"}'
mkp v6 '{"name":"v 6"}'
mkp v7 '[]'
mkp v8 ''
mkp v9 '{"name":"v9","mcpServers":{"x":{"command":5}}}'
mkdir -p $M/plugins/v10/hooks $M/plugins/v10/commands $M/plugins/v10/skills/bad $M/plugins/v10/agents; echo '{bad' > $M/plugins/v10/hooks/hooks.json; printf -- '---\ndescription: [unclosed\n---\nbody\n' > $M/plugins/v10/commands/c.md; printf 'no frontmatter\n' > $M/plugins/v10/skills/bad/SKILL.md; printf -- '---\nname: a\n---\nno description\n' > $M/plugins/v10/agents/a.md
python3 - <<P
import json
p='$M/.claude-plugin/marketplace.json'; d=json.load(open(p))
for n in ['v1','v2','v3','v4','v5','v6','v7','v8','v9','v10']: d['plugins'].append({'name':n,'source':'./plugins/'+n})
json.dump(d,open(p,'w'))
P
r plugin marketplace add ./mk
for n in v1 v2 v3 v4 v5 v6 v7 v8 v9 v10; do r plugin install $n@localmk; done
r plugin list
r plugin install alpha@localmk
sed -i 's/1.2.3/1.3.0/' $M/plugins/alpha/.claude-plugin/plugin.json
r plugin update alpha
r plugin update alpha --json
r plugin list
sed -i 's/"version":"1.2.3"/"version":"2.0.0"/' $M/.claude-plugin/marketplace.json
r plugin update alpha --json
r plugin marketplace update localmk
r plugin update alpha
r plugin list --json
for n in alpha v1 v2 v3 v4 v5 v6 v7 v8 v9 v10 broken beta gamma nope; do r plugin validate $M/plugins/$n; done
r plugin validate $M
r plugin validate $M/.claude-plugin/marketplace.json
r plugin validate $M/plugins/alpha/.claude-plugin/plugin.json
r plugin validate
r plugin validate $M/plugins/alpha --json
for n in v4 v10; do r plugin details $n; done
