. $T/cases/fix.sh
sk() { mkdir -p "$1"; printf -- "$2" > "$1/SKILL.md"; }
cmd() { mkdir -p "$(dirname "$1")"; printf -- "$2" > "$1"; }
sk $CFG/skills/uskill '---\nname: uskill\ndescription: User skill\n---\nUser skill body $ARGUMENTS.\n'
sk $W/$D/skills/pskill '---\ndescription: Project skill with args\nargument-hint: [a] [b]\nallowed-tools: Read, Bash(ls:*)\n---\nProject skill: all=$ARGUMENTS first=$1 second=$2\n'
sk $W/$D/skills/nomodel '---\ndescription: Not for the model\ndisable-model-invocation: true\n---\nNOMODEL BODY\n'
sk $W/$D/skills/nouser '---\ndescription: Not for the user\nuser-invocable: false\n---\nNOUSER BODY $ARGUMENTS\n'
sk $W/$D/skills/named '---\nname: other-name\ndescription: Folder named, name says other\n---\nNAMED BODY\n'
sk $W/$D/skills/zfirst '---\nname: aaa-display\ndescription: Folder zfirst shown as aaa-display\n---\nZ BODY\n'
sk $W/$D/skills/badname '---\nname: has space\ndescription: Name with a space\n---\nBADNAME BODY\n'
sk $W/$D/skills/colon '---\nname: a:b\ndescription: Name with a colon\n---\nCOLON BODY\n'
sk $W/$D/skills/unclosed '---\ndescription: Never closed\nUNCLOSED BODY\n'
sk $W/$D/skills/multi '---\ndescription: |\n  Line one of many.\n  Line two.\nallowed-tools:\n  - Read\n  - Grep\n---\nMULTI BODY\n'
sk $W/$D/skills/listdesc '---\ndescription:\n  - a\n  - b\n---\nLISTDESC BODY\n'
sk $W/$D/skills/emptyfm '---\n---\nEMPTYFM BODY first line\nsecond\n'
sk $W/$D/skills/heading '# A heading\n\nParagraph after heading.\n'
sk $W/$D/skills/forked '---\ndescription: Forked skill\ncontext: fork\n---\nFORKED BODY $ARGUMENTS\n'
sk "$W/$D/skills/With Space" '---\ndescription: Folder with a space\n---\nSPACE BODY\n'
sk $W/$D/skills/UPPER '---\ndescription: Upper folder\n---\nUPPER BODY\n'
cmd $W/$D/commands/pc.md '---\ndescription: Project command\nargument-hint: <x>\n---\nProject command got: $ARGUMENTS\n'
cmd $W/$D/commands/pskill.md '---\ndescription: Command with the name of a skill\n---\nCOMMAND PSKILL\n'
echo 'note content' > $W/note.txt
# a plugin from a folder
PL=$W/plug
mkdir -p $PL/.claude-plugin $PL/commands $PL/agents $PL/skills/psk $PL/skills/folder $PL/hooks
echo '{"name":"plug","version":"0.0.1","description":"A plugin dir"}' > $PL/.claude-plugin/plugin.json
printf -- '---\ndescription: Plugin skill\n---\nPLUGIN SKILL BODY root=${CLAUDE_PLUGIN_ROOT} data=${CLAUDE_PLUGIN_DATA} args=$ARGUMENTS\n' > $PL/skills/psk/SKILL.md
printf -- '---\nname: renamed\ndescription: Plugin skill with a name\n---\nRENAMED BODY\n' > $PL/skills/folder/SKILL.md
printf -- '---\ndescription: Plugin command\n---\nPLUGIN COMMAND BODY $ARGUMENTS\n' > $PL/commands/pcmd.md
printf -- '---\nname: pagent\ndescription: Plugin agent\ntools: Read\n---\nYou are the plugin agent.\n' > $PL/agents/pagent.md
echo '{"hooks":{"UserPromptSubmit":[{"hooks":[{"type":"command","command":"echo plug-hook-context"}]}]}}' > $PL/hooks/hooks.json
echo '{"mcpServers":{"psrv":{"command":"python3","args":["'$T'/srv/srv.py"],"env":{"SRV_MODE":"toolsonly"}}}}' > $PL/.mcp.json

cmd $W/$D/commands/zzz.md '---\ndescription: Project command zzz\n---\nZZZ\n'
cmd $CFG/commands/aaa.md '---\ndescription: User command aaa\n---\nAAA\n'
cmd $CFG/commands/mmm.md '---\ndescription: User command mmm\n---\nMMM\n'
sk $CFG/skills/zuser '---\ndescription: User skill z\n---\nZ\n'
sk $CFG/skills/Buser '---\ndescription: User skill B\n---\nB\n'
mkdir -p $W/$D/output-styles; printf -- '---\nname: Terse\ndescription: short\n---\nBe terse.\n' > $W/$D/output-styles/terse.md
S=$T/srv/srv.py
J() { echo "{\"command\":\"python3\",\"args\":[\"$S\"],\"env\":{\"SRV_MODE\":\"${1:-toolsonly}\"}}"; }
r mcp add -s user zu -e SRV_MODE=toolsonly -- python3 $S
r mcp add -s user au -e SRV_MODE=toolsonly -- python3 $S
r mcp add zl -e SRV_MODE=toolsonly -- python3 $S
r mcp add hl -e SRV_MODE=hang -- python3 $S
r mcp add al -e SRV_MODE=toolsonly -- python3 $S
echo "{\"mcpServers\":{\"zp\":$(J),\"ap\":$(J)}}" > $W/.mcp.json
echo '{"enableAllProjectMcpServers":true}' > $W/$D/settings.local.json
show() { python3 -c "
import json,sys
d=json.loads(sys.stdin.readline())
for k in ('slash_commands','skills','agents','plugins','mcp_servers','output_style'): print(k, json.dumps(d.get(k)))"; }
i() { echo "\$ $N -p hi $*"; $P -p 'hi there' --output-format stream-json --verbose "$@" </dev/null | head -1 | show; }
i
i --plugin-dir $PL
i --plugin-dir $PL --mcp-config "{\"mcpServers\":{\"zd\":$(J),\"ad\":$(J)}}"
i --settings '{"outputStyle":"terse"}'
i --settings '{"outputStyle":"Terse"}'
i --settings '{"outputStyle":"explanatory"}'
i --settings '{"outputStyle":"nosuch"}'
