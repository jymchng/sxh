//go:build unix

package server

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/pkg/client"
)

func permOf(t *testing.T, path string) fs.FileMode {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

// isStagingDir reports whether e is a staging directory of the unix
// transport: os.MkdirTemp(dir, ".s") names it ".s" and digits.
func isStagingDir(e fs.DirEntry) bool {
	rest, ok := strings.CutPrefix(e.Name(), ".s")
	return ok && e.IsDir() && rest != "" && strings.Trim(rest, "0123456789") == ""
}

// The socket is the local trust boundary: only the daemon's user may
// connect, whatever the umask (0002 used to leave it group-writable).
func TestUnixSocketIsPrivate(t *testing.T) {
	d := newTestDaemon(t)
	for _, mask := range []int{0, 0o002, 0o022} {
		old := syscall.Umask(mask)
		sock := filepath.Join(d.Dir, "perm.sock")
		ut := NewUnixTransport(d.Srv, sock)
		err := ut.Start()
		syscall.Umask(old)
		if err != nil {
			t.Fatalf("umask %o: %v", mask, err)
		}
		fi, err := os.Lstat(sock)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode()&os.ModeSocket == 0 || fi.Mode().Perm() != 0o600 {
			t.Fatalf("umask %o: socket mode %v, want srw-------", mask, fi.Mode())
		}
		// It serves at its final path.
		c, err := client.DialUnix(context.Background(), sock, client.Options{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Health(context.Background()); err != nil {
			t.Fatalf("health: %v", err)
		}
		c.Close()
		// The private staging directory (os.MkdirTemp(dir, ".s"): ".s"
		// and digits) is gone. The directory is also the daemon's home,
		// whose own files (.stats-cache.json, .scheduled_tasks.json and
		// their temporary copies) start with ".s" too.
		entries, _ := os.ReadDir(d.Dir)
		for _, e := range entries {
			if isStagingDir(e) {
				t.Fatalf("staging directory left behind: %s", e.Name())
			}
		}
		if err := ut.Stop(context.Background()); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(sock); !os.IsNotExist(err) {
			t.Fatalf("socket not removed on stop: %v", err)
		}
	}
}

// A path that barely fits the socket address limit cannot be staged in a
// subdirectory; the fallback still creates it 0600.
func TestUnixSocketLongPathFallback(t *testing.T) {
	d := newTestDaemon(t)
	base, err := os.MkdirTemp("/tmp", "sxl")
	if err != nil {
		t.Skipf("no /tmp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	// sun_path holds 108 bytes on Linux and 104 on the BSDs, including
	// the terminating NUL.
	const target = 100
	long := filepath.Join(base, strings.Repeat("d", target-len(base)-3))
	if err := os.Mkdir(long, 0o700); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(long, "s")
	if _, err := listenPrivateStaged(filepath.Join(long, "probe")); err == nil {
		t.Fatal("the staged bind fits: this test does not reach the fallback")
	}
	old := syscall.Umask(0)
	ut := NewUnixTransport(d.Srv, sock)
	err = ut.Start()
	syscall.Umask(old)
	if err != nil {
		t.Fatalf("start on a %d-byte path: %v", len(sock), err)
	}
	defer ut.Stop(context.Background())
	if m := permOf(t, sock); m != 0o600 {
		t.Fatalf("socket mode %o, want 600", m)
	}
	if got := syscall.Umask(old); got != old {
		t.Fatalf("umask not restored: %o", got)
	}
}

// runtime.capabilities lists the transports this daemon serves.
func TestCapabilitiesTransportsFollowHTTPEnabled(t *testing.T) {
	off := newGuardDaemon(t, nil, func(c *config.Config) { c.HTTP.Enabled = false })
	if got := strings.Join(off.Srv.transports(), ","); got != "unix" {
		t.Fatalf("http disabled: transports = %q, want unix", got)
	}
	on := newGuardDaemon(t, nil, nil)
	if got := strings.Join(on.Srv.transports(), ","); got != "unix,http,ws" {
		t.Fatalf("http enabled: transports = %q", got)
	}
	// Through the protocol, over the Unix socket.
	sock := filepath.Join(off.Dir, "caps.sock")
	ut := NewUnixTransport(off.Srv, sock)
	if err := ut.Start(); err != nil {
		t.Fatal(err)
	}
	defer ut.Stop(context.Background())
	c, err := client.DialUnix(context.Background(), sock, client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var caps struct {
		Transports []string `json:"transports"`
	}
	if err := c.Do(context.Background(), "runtime.capabilities", map[string]any{}, &caps); err != nil {
		t.Fatal(err)
	}
	if len(caps.Transports) != 1 || caps.Transports[0] != "unix" {
		t.Fatalf("runtime.capabilities transports = %v, want [unix]", caps.Transports)
	}
}

// An installation created by an older daemon (0755 directories, 0644
// database) is tightened at startup; a fresh one is created private.
func TestStartupTightensExistingState(t *testing.T) {
	old := syscall.Umask(0o002)
	defer syscall.Umask(old)

	dataDir := filepath.Join(t.TempDir(), "data") // created by the daemon
	cfg := config.Default()
	cfg.Workspace.RequireTrust = false // sessions in temporary folders nobody trusted
	cfg.DataDir = dataDir
	cfg.DerivePaths()
	cfg.Log.Level = "error"
	dbPath, artDir := cfg.Database.Path, cfg.Artifacts.Dir
	start := func() *application.Services {
		t.Helper()
		c := cfg
		app, err := application.New(context.Background(), &c, observability.NewNopLogger())
		if err != nil {
			t.Fatalf("application.New: %v", err)
		}
		return app
	}
	app := start()
	check := func(when string) {
		t.Helper()
		for _, dir := range []string{dataDir, artDir} {
			if m := permOf(t, dir); m != 0o700 {
				t.Errorf("%s: %s is %o, want 700", when, dir, m)
			}
		}
		for _, f := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
			if _, err := os.Lstat(f); os.IsNotExist(err) {
				continue
			}
			if m := permOf(t, f); m != 0o600 {
				t.Errorf("%s: %s is %o, want 600", when, f, m)
			}
		}
	}
	check("fresh installation")

	if _, err := os.Lstat(dbPath + "-wal"); err != nil {
		t.Fatalf("no WAL file to check: %v", err)
	}
	// Loosen everything, as an older daemon under umask 0002/0022 left it.
	for _, dir := range []string{dataDir, artDir} {
		if err := os.Chmod(dir, 0o775); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
		if err := os.Chmod(f, 0o644); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	_ = app.Close(context.Background())
	app = start()
	defer app.Close(context.Background())
	check("after restart")
}

// In a private (0700) directory the socket is bound at its own path, so
// `ss -xlp` names it (as for Claude Code's sockets); elsewhere it is
// bound under a staging name and renamed.
func TestListenPrivateBindsRealPathInPrivateDir(t *testing.T) {
	dir, err := os.MkdirTemp("", "lp")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "a.sock")
	ln, err := listenPrivate(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if ln.Addr().String() != path || permOf(t, path) != 0o600 {
		t.Fatalf("private dir: bound %s, mode %v", ln.Addr(), permOf(t, path))
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path2 := filepath.Join(dir, "b.sock")
	ln2, err := listenPrivate(path2)
	if err != nil {
		t.Fatal(err)
	}
	defer ln2.Close()
	if ln2.Addr().String() == path2 || permOf(t, path2) != 0o600 {
		t.Fatalf("shared dir: bound %s, mode %v", ln2.Addr(), permOf(t, path2))
	}
}
