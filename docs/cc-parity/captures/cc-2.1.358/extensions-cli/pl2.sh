. fix.sh; mkfix
s() { echo "\$ $N $*"; $P "$@" </dev/null >$H/o 2>$H/e; c=$?; echo "stdout<<$(cat -A $H/o)>>"; echo "stderr<<$(cat -A $H/e)>>"; echo "[exit $c]"; }
s plugin marketplace add ./mk
s plugin marketplace add ./mk
s plugin marketplace add ./nope
s plugin install alpha
s plugin install nope@localmk
s plugin install alpha@nomk
s plugin install broken@localmk
s plugin install -s bogus alpha
s plugin install gamma@localmk
s plugin disable alpha
s plugin enable alpha
s plugin update alpha
s plugin update nope
s plugin details nope
s plugin uninstall nope
s plugin marketplace update
s plugin marketplace update localmk
s plugin marketplace update nomk
s plugin marketplace remove nomk
s plugin uninstall gamma
s plugin uninstall alpha
s plugin uninstall alpha --keep-data
s plugin marketplace remove localmk
s mcp add x -- /bin/true
s mcp add x -- /bin/true
s mcp get nope
s mcp remove nope
s mcp add-json j '{bad'
