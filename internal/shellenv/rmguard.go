package shellenv

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
)

// The rm guard (Claude Code 2.1.347, D347-04): a folder of the sxh home
// (~/.sxh/rm-guard, as Claude Code's ~/.claude/rm-guard) holds an `rm`
// script that the shell of every command finds first on PATH. It refuses
// to remove the home folder, a folder that holds it, the whole disk, a
// mounted drive or a top-level folder, also when a script or `bash -c`
// runs rm, and otherwise runs the real rm. Claude Code does not install
// it on self-hosted runners or with a temporary config folder; sxh not
// with a data directory in the temporary directory (tests, throwaway
// daemons). A program that names /bin/rm in full is not stopped.

// RmGuardDir is the guard's folder name in the sxh home.
const RmGuardDir = "rm-guard"

// RmGuardRefusal is what the guard prints (Claude Code 2.1.347).
const RmGuardRefusal = "This command could delete a whole drive, your home folder, or a top-level folder."

// RmGuardScript is the guard's rm for the folder dir.
func RmGuardScript(dir string) string {
	return `#!/bin/sh
# sxh rm guard: refuses to remove the home folder, a folder that holds it,
# the whole disk, a mounted drive or a top-level folder; else runs rm.
_sxh_guard=` + Quote(dir) + `
unset CDPATH
_sxh_refuse() {
  echo ` + Quote(RmGuardRefusal) + ` >&2
  exit 1
}
_sxh_home=
if [ -n "${HOME-}" ]; then _sxh_home=$(cd -P -- "$HOME" 2>/dev/null && pwd -P); fi
_sxh_ops=1
for _sxh_a in "$@"; do
  if [ "$_sxh_ops" = 1 ]; then
    case $_sxh_a in
      --) _sxh_ops=0; continue ;;
      -?*) continue ;;
    esac
  fi
  [ -n "$_sxh_a" ] || continue
  # A link without a trailing slash is removed alone.
  case $_sxh_a in
    */) _sxh_t=$(cd -P -- "$_sxh_a" 2>/dev/null && pwd -P) ;;
    *) _sxh_t=
       if [ ! -L "$_sxh_a" ] && [ -d "$_sxh_a" ]; then _sxh_t=$(cd -P -- "$_sxh_a" 2>/dev/null && pwd -P); fi ;;
  esac
  [ -n "$_sxh_t" ] || continue
  case $_sxh_t in
    /) _sxh_refuse ;;
    /*/*) ;;
    /*) _sxh_refuse ;;
  esac
  if [ -n "$_sxh_home" ]; then
    case $_sxh_home/ in
      "$_sxh_t"/*) _sxh_refuse ;;
    esac
  fi
  # A mounted drive (/mnt/x, /media/u/x, /Volumes/x, /run/media/u/x):
  # looked up only that close to the root, to keep large rms fast.
  case $_sxh_t in
    /*/*/*/*/*) ;;
    *) _sxh_m=$(df -P -- "$_sxh_t" 2>/dev/null | awk 'NR==2 {print $NF}')
       [ "$_sxh_m" = "$_sxh_t" ] && _sxh_refuse ;;
  esac
done
# The real rm: the PATH without this folder.
_sxh_p=
_sxh_rest=${PATH-}:
while [ -n "$_sxh_rest" ]; do
  _sxh_e=${_sxh_rest%%:*}
  _sxh_rest=${_sxh_rest#*:}
  [ "$_sxh_e" = "$_sxh_guard" ] || _sxh_p=${_sxh_p:+$_sxh_p:}$_sxh_e
done
PATH=$_sxh_p
export PATH
exec rm "$@"
`
}

// InstallRmGuard writes the guard into dir (created 0700) and returns
// dir. It is not installed when dir lies in the temporary directory
// ("" is returned).
func InstallRmGuard(dir string) (string, error) {
	if dir == "" || !filepath.IsAbs(dir) || inTempDir(dir) {
		return "", nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	want := []byte(RmGuardScript(dir))
	file := filepath.Join(dir, "rm")
	if have, err := os.ReadFile(file); err == nil && bytes.Equal(have, want) {
		if fi, err := os.Stat(file); err == nil && fi.Mode().Perm()&0o111 != 0 {
			return dir, nil
		}
	}
	tmp, err := os.CreateTemp(dir, ".rm-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(want); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Chmod(0o755); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmp.Name(), file); err != nil {
		return "", err
	}
	return dir, nil
}

// inTempDir reports whether dir is in the temporary directory.
func inTempDir(dir string) bool {
	for _, t := range []string{os.TempDir(), "/tmp"} {
		t = filepath.Clean(t)
		if dir == t || strings.HasPrefix(filepath.Clean(dir), t+string(filepath.Separator)) {
			return true
		}
	}
	return false
}
