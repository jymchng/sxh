. $T/cases/fix.sh
w() { mkdir -p "$(dirname "$1")"; printf -- "$2" > "$1"; }
mkdir -p $W/modp/.claude-plugin $W/modp/hooks $W/badmod/.claude-plugin $W/badmod/hooks
w $W/modp/.claude-plugin/plugin.json '{ "name": "modp", "version": "0.1.0", "description": "A probe mod" }\n'
w $W/modp/hooks/hooks.json '{ "modules": ["./register.js"] }\n'
cat > $W/modp/hooks/register.js <<'JS'
export function register(on) {
  on('prompt.submit', ($, e, next) =>
    e.text.startsWith('SUFFIX') ? next({ ...e, text: `${e.text} [suffixed by mod]` }) : next(e))
  on('classic.PreToolUse', ($, e, next) => {
    if (e.tool !== 'Bash') return next(e)
    const command = String(e.command ?? '')
    if (command.includes('rm ')) return { deny: 'modp: rm is not allowed here' }
    return next(e)
  })
}
JS
w $W/badmod/.claude-plugin/plugin.json '{ "name": "badmod", "version": "0.1.0" }\n'
w $W/badmod/hooks/hooks.json '{ "modules": ["./register.js"] }\n'
w $W/badmod/hooks/register.js 'export function register(on) {\n  on("prompt.submit", ($, e, next) => next(e)\n}\n'
r plugin validate $W/modp
r plugin validate $W/badmod
q() { echo "\$ $N -p '$1' $2"; $P -p "$1" --allowedTools "Bash" $2 </dev/null 2>&1 | cut -c1-400; echo "[exit $?]"; }
q 'SUFFIX hello' "--plugin-dir $W/modp"
q 'plain hello' "--plugin-dir $W/modp"
q 'do T_RM' "--plugin-dir $W/modp"
q 'do T_ECHO' "--plugin-dir $W/modp"
q 'SUFFIX bad' "--plugin-dir $W/badmod"
q 'SUFFIX both' "--plugin-dir $W/badmod --plugin-dir $W/modp"
