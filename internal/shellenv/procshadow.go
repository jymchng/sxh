package shellenv

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// procShadowsTemplate shadows pgrep, pidwait and pkill in the snapshot on
// Linux, as Claude Code's snapshot does ("# Shadow pgrep and pidwait to
// leave their own ancestors out of the results", "# Shadow pkill to
// refuse patterns matching the CLI process"). The command's text is part
// of the wrapping shell's command line, so without them `pkill -f
// <pattern from the command>` ends the command itself and `pgrep -f` lists
// its shell (Claude Code 2.1.348; 2.1.349: `pgrep -f X` loops never ended
// and `kill $(pgrep -f X)` ended Claude Code). With --ignore-ancestors
// (procps-ng 4.0.4) the shell and its ancestors are left out; sxh's own
// processes (a `sxh -p "<prompt>"` holding the pattern, the daemon) are
// left out of pgrep's list and skipped by pkill. @SELF@ is the test of a
// pid ($1) being one of sxh's programs.
const procShadowsTemplate = `# Shadow pgrep and pidwait to leave their own ancestors out of the results
# Shadow pkill to refuse patterns matching sxh's own processes
unalias pgrep pidwait pkill 2>/dev/null || true
__sxh_is_self() {
  case "$1" in ''|*[!0-9]*) return 1 ;; esac
  { @SELF@; } 2>/dev/null
}
__sxh_has_anc() {
  case "$(command "$1" --help 2>&1)" in *--ignore-ancestors*) return 0 ;; esac
  return 1
}
function pgrep {
  if __sxh_has_anc pgrep; then set -- --ignore-ancestors ${1+"$@"}; fi
  local __sxh_out __sxh_rc __sxh_l __sxh_keep= __sxh_n=0 __sxh_skip=0
  __sxh_out="$(command pgrep ${1+"$@"})"
  __sxh_rc=$?
  if [ "$__sxh_rc" != 0 ]; then
    [ -z "$__sxh_out" ] || printf '%s\n' "$__sxh_out"
    return "$__sxh_rc"
  fi
  while IFS= read -r __sxh_l; do
    if __sxh_is_self "${__sxh_l%% *}"; then __sxh_skip=1; continue; fi
    __sxh_keep="$__sxh_keep$__sxh_l
"
    __sxh_n=$((__sxh_n + 1))
  done <<__SXH_PGREP__
$__sxh_out
__SXH_PGREP__
  if [ "$__sxh_skip" = 0 ]; then printf '%s\n' "$__sxh_out"; return 0; fi
  [ "$__sxh_n" -gt 0 ] || return 1
  printf '%s' "$__sxh_keep"
}
function pidwait {
  if __sxh_has_anc pidwait; then set -- --ignore-ancestors ${1+"$@"}; fi
  command pidwait ${1+"$@"}
}
function pkill {
  local __sxh_sig= __sxh_echo= __sxh_pids __sxh_p __sxh_self= __sxh_rc=1
  local -a __sxh_rest
  __sxh_rest=()
  case "$1" in
    -[0-9]*|-SIG*|-sig*|-HUP|-INT|-QUIT|-ILL|-TRAP|-ABRT|-BUS|-FPE|-KILL|-USR1|-SEGV|-USR2|-PIPE|-ALRM|-TERM|-STKFLT|-CHLD|-CONT|-STOP|-TSTP|-TTIN|-TTOU|-URG|-XCPU|-XFSZ|-VTALRM|-PROF|-WINCH|-IO|-POLL|-PWR|-SYS|-RTMIN*|-RTMAX*|-hup|-int|-quit|-kill|-term|-stop|-cont|-usr1|-usr2)
      __sxh_sig=$1; shift ;;
  esac
  while [ $# -gt 0 ]; do
    case "$1" in
      --signal) __sxh_sig=-$2; shift ;;
      --signal=*) __sxh_sig=-${1#--signal=} ;;
      -e|--echo) __sxh_echo=1 ;;
      *) __sxh_rest+=("$1") ;;
    esac
    shift
  done
  if __sxh_has_anc pkill; then __sxh_rest=(--ignore-ancestors ${__sxh_rest[@]+"${__sxh_rest[@]}"}); fi
  __sxh_pids="$(command pgrep ${__sxh_rest[@]+"${__sxh_rest[@]}"} 2>/dev/null)"
  while IFS= read -r __sxh_p; do
    if __sxh_is_self "$__sxh_p"; then __sxh_self="$__sxh_self $__sxh_p"; fi
  done <<__SXH_PKILL__
$__sxh_pids
__SXH_PKILL__
  if [ -z "$__sxh_self" ]; then
    command pkill ${__sxh_sig:+"$__sxh_sig"} ${__sxh_echo:+-e} ${__sxh_rest[@]+"${__sxh_rest[@]}"}
    return $?
  fi
  for __sxh_p in $(printf '%s' "$__sxh_self"); do
    printf 'pkill: skipped PID %s to keep sxh running.\n' "$__sxh_p" >&2
  done
  case "$__sxh_sig" in -sig*|-[a-z]*) __sxh_sig="-$(printf '%s' "${__sxh_sig#-}" | command tr a-z A-Z)" ;; esac
  while IFS= read -r __sxh_p; do
    case "$__sxh_p" in ''|*[!0-9]*) continue ;; esac
    case "$__sxh_self " in *" $__sxh_p "*) continue ;; esac
    if kill ${__sxh_sig:--TERM} "$__sxh_p" 2>/dev/null; then
      __sxh_rc=0
      [ -z "$__sxh_echo" ] || printf 'killed (pid %s)\n' "$__sxh_p"
    fi
  done <<__SXH_PKILL__
$__sxh_pids
__SXH_PKILL__
  return "$__sxh_rc"
}
`

// selfExecutables lists the programs of sxh on this machine: the running
// one and sxh and sxh-daemon beside it or on PATH.
func selfExecutables() []string {
	var out []string
	add := func(p string) {
		if p == "" {
			return
		}
		if r, err := filepath.EvalSymlinks(p); err == nil {
			p = r
		}
		if st, err := os.Stat(p); err != nil || !st.Mode().IsRegular() {
			return
		}
		for _, q := range out {
			if q == p {
				return
			}
		}
		out = append(out, p)
	}
	if self, err := os.Executable(); err == nil {
		add(self)
		for _, n := range []string{"sxh", "sxh-daemon"} {
			add(filepath.Join(filepath.Dir(self), n))
		}
	}
	for _, n := range []string{"sxh", "sxh-daemon"} {
		if p, err := exec.LookPath(n); err == nil {
			add(p)
		}
	}
	return out
}

// procShadows returns the snapshot's shadows of pgrep, pidwait and pkill
// ("" outside Linux, where Claude Code 2.1.348's fix applies).
func procShadows(selfExes []string) string {
	if runtime.GOOS != "linux" {
		return ""
	}
	test := "false"
	if len(selfExes) > 0 {
		var parts []string
		for _, p := range selfExes {
			parts = append(parts, "[ /proc/$1/exe -ef "+Quote(p)+" ]")
		}
		test = strings.Join(parts, " || ")
	}
	return strings.ReplaceAll(procShadowsTemplate, "@SELF@", test)
}
