package sandbox

import "strconv"

// watchScript runs a command ("$@" after the first argument) that ends
// with the process $1: once that one is gone, what is left of the
// command's process group is killed. The watching shell looks every
// second and goes away with the command.
const watchScript = `d=$1; shift
( while kill -0 "$d" 2>/dev/null; do kill -0 "$$" 2>/dev/null || exit 0; sleep 1; done; kill -KILL 0 ) </dev/null >/dev/null 2>&1 &
exec "$@"`

// endWith makes argv end when the process pid does. The macOS sandbox has
// no --die-with-parent: without it a command goes on after the daemon was
// killed (Claude Code 2.1.354 fixed the same, D354-86). The command must
// lead a process group of its own, as those the daemon starts do.
func endWith(pid int, argv []string) []string {
	return append([]string{"/bin/sh", "-c", watchScript, "sxh-sandbox", strconv.Itoa(pid)}, argv...)
}
