package server

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"

	"github.com/sxh-io/sxh/internal/fsperm"
)

// listenPrivate listens on a Unix socket at path that only the daemon's
// user can connect to (mode 0600).
//
// The socket is the trust boundary of the local transport: without
// auth.tokens every connection is admin. bind(2) creates the socket file
// with 0777 minus the umask (0775 with the common umask 0002), so a
// chmod after net.Listen leaves a window in which another user can
// connect. Changing the umask around the bind would close it, but the
// umask is process-wide and other goroutines create files.
//
// Instead the socket is bound inside a new directory that only the
// daemon's user can enter (0700), given mode 0600 there, and then
// renamed to its final path: it is never reachable with a wider mode. A
// rename keeps a bound socket listening.
//
// In a private directory (a real directory of the daemon's user that no
// one else can enter: 0700, as the verified runtime directory and the
// session socket folder) nobody else can reach the socket during that
// window, so it is bound at its final path and then set to 0600. The
// kernel keeps the bound address: `ss -xlp` then shows the real path, as
// it does for Claude Code's sockets, instead of the staging name.
func listenPrivate(path string) (net.Listener, error) {
	if privateDir(filepath.Dir(path)) {
		ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
		if err != nil {
			return nil, err
		}
		ln.SetUnlinkOnClose(false) // the transport removes its path itself
		if err := os.Chmod(path, fsperm.FileMode); err != nil {
			_ = ln.Close()
			return nil, err
		}
		return ln, nil
	}
	ln, err := listenPrivateStaged(path)
	if errors.Is(err, errStagedBind) {
		// The staging name is a few bytes longer than path and can exceed
		// the socket address limit when path barely fits.
		return listenWithUmask(path)
	}
	return ln, err
}

// errStagedBind reports that the socket could not be bound at its
// staging name.
var errStagedBind = errors.New("bind in staging directory")

func listenPrivateStaged(path string) (net.Listener, error) {
	dir := filepath.Dir(path)
	// os.MkdirTemp creates the directory with mode 0700.
	tmpDir, err := os.MkdirTemp(dir, ".s")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmpDir)
	if err := os.Chmod(tmpDir, fsperm.DirMode); err != nil {
		return nil, err
	}
	tmp := filepath.Join(tmpDir, "s")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: tmp, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errStagedBind, err)
	}
	// The listener would unlink the temporary name on Close; the
	// transport removes the final path itself.
	ln.SetUnlinkOnClose(false)
	fail := func(err error) (net.Listener, error) {
		_ = ln.Close()
		_ = os.Remove(tmp)
		return nil, err
	}
	if err := os.Chmod(tmp, fsperm.FileMode); err != nil {
		return fail(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fail(err)
	}
	return ln, nil
}

// listenWithUmask is the fallback of listenPrivate: it binds path
// directly under a umask that leaves the socket 0600 from the start. The
// umask is process-wide, so files other goroutines create during the
// bind get the same restriction; that is why it is only the fallback.
func listenWithUmask(path string) (net.Listener, error) {
	restore := restrictUmask()
	ln, err := net.Listen("unix", path)
	restore()
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, fsperm.FileMode); err != nil {
		_ = ln.Close()
		return nil, err
	}
	return ln, nil
}

// privateDir reports whether dir is a real directory (not a symlink) of
// the daemon's user that no other user can enter or write.
func privateDir(dir string) bool {
	fi, err := os.Lstat(dir)
	if err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		return false
	}
	return fi.Mode().Perm()&0o077 == 0 && ownedByMe(fi)
}
