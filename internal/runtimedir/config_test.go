package runtimedir

import (
	"bytes"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
)

// shortDir is a temp directory with a short path: socket addresses are
// limited to about 104 bytes.
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "rd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// loaded returns a configuration as config.Load builds it for a data
// directory, with the runtime directory pinned under base.
func loaded(t *testing.T, base string) *config.Config {
	t.Helper()
	t.Setenv("SXH_DATA_DIR", filepath.Join(base, "data"))
	t.Setenv("SXH_SOCKET_PATH", "")
	t.Setenv("SXH_RUNTIME_DIR", filepath.Join(base, "rt"))
	t.Setenv("XDG_RUNTIME_DIR", "")
	cfg, err := config.Load("", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.SocketDefault || cfg.Socket.Path != config.LegacySocketPath(cfg.DataDir) {
		t.Fatalf("Load: default %v path %s", cfg.SocketDefault, cfg.Socket.Path)
	}
	return cfg
}

func listen(t *testing.T, path string) net.Listener {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln
}

func TestForDaemonPutsSocketInRuntimeDir(t *testing.T) {
	base := shortDir(t)
	cfg := loaded(t, base)
	if err := ForDaemon(cfg, nil); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(base, "rt", instanceDir(Options{DataDir: cfg.DataDir}), SocketName)
	if cfg.Socket.Path != want || cfg.Runtime.Source != SourceEnv || cfg.Runtime.Dir != filepath.Dir(want) || len(cfg.Runtime.Refused) != 0 {
		t.Fatalf("socket %s runtime %+v", cfg.Socket.Path, cfg.Runtime)
	}
	// The client resolves the same path.
	client := loaded(t, base)
	ForClient(client)
	if client.Socket.Path != want {
		t.Fatalf("client socket %s, daemon socket %s", client.Socket.Path, want)
	}
	// Cleanup removes the daemon's own (empty) subfolder only.
	Cleanup(cfg)
	if _, err := os.Lstat(cfg.Runtime.Dir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("the empty instance folder was kept")
	}
	if _, err := os.Lstat(filepath.Join(base, "rt")); err != nil {
		t.Fatal("the runtime base was removed")
	}
}

func TestForDaemonKeepsExplicitSocket(t *testing.T) {
	base := shortDir(t)
	t.Setenv("SXH_DATA_DIR", filepath.Join(base, "data"))
	t.Setenv("SXH_RUNTIME_DIR", filepath.Join(base, "rt"))
	explicit := filepath.Join(base, "mine", "d.sock")
	t.Setenv("SXH_SOCKET_PATH", explicit)
	cfg, err := config.Load("", nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SocketDefault {
		t.Fatal("SXH_SOCKET_PATH counted as default")
	}
	if err := ForDaemon(cfg, nil); err != nil {
		t.Fatal(err)
	}
	if cfg.Socket.Path != explicit || cfg.Runtime.Source != SourceExplicit || cfg.Runtime.Dir != filepath.Dir(explicit) {
		t.Fatalf("socket %s runtime %+v", cfg.Socket.Path, cfg.Runtime)
	}
	// Nothing was resolved or created for an explicit path.
	if _, err := os.Lstat(filepath.Join(base, "rt")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("the runtime directory was created although the socket is explicit")
	}
	ForClient(cfg)
	if cfg.Socket.Path != explicit {
		t.Fatal("ForClient changed an explicit path")
	}
}

func TestForDaemonLogsRefusalAndFallsBack(t *testing.T) {
	base := shortDir(t)
	cfg := loaded(t, base)
	// SXH_RUNTIME_DIR is a file: refused, the temp candidate is used.
	if err := os.WriteFile(filepath.Join(base, "rt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", base)
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	if err := ForDaemon(cfg, log); err != nil {
		t.Fatal(err)
	}
	if cfg.Runtime.Source != SourceTemp || !strings.HasPrefix(cfg.Socket.Path, base) || filepath.Base(cfg.Socket.Path) != SocketName {
		t.Fatalf("socket %s runtime %+v", cfg.Socket.Path, cfg.Runtime)
	}
	if len(cfg.Runtime.Refused) != 1 || cfg.Runtime.Refused[0].Source != SourceEnv || !strings.Contains(cfg.Runtime.Refused[0].Reason, "is not a directory") {
		t.Fatalf("refused: %+v", cfg.Runtime.Refused)
	}
	out := buf.String()
	for _, want := range []string{"level=WARN", "runtime directory refused", "is not a directory", "SXH_RUNTIME_DIR / XDG_RUNTIME_DIR", "--socket", "source=SXH_RUNTIME_DIR", cfg.Runtime.Dir} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
}

// The TUI resolves the path and starts the daemon with --socket: the
// daemon verifies that directory itself and never listens in one that
// fails.
func TestForDaemonVerifiesExplicitSocketInRuntimeDir(t *testing.T) {
	skipWithoutOwners(t)
	base := shortDir(t)
	cfg := loaded(t, base)
	res, err := Resolve(Options{DataDir: cfg.DataDir})
	if err != nil {
		t.Fatal(err)
	}
	cfg.Socket.Path, cfg.SocketDefault = res.Socket, false
	if err := ForDaemon(cfg, nil); err != nil {
		t.Fatal(err)
	}
	if cfg.Runtime.Source != SourceEnv || cfg.Runtime.Dir != res.Dir {
		t.Fatalf("runtime: %+v", cfg.Runtime)
	}
	// Now someone else owns that directory.
	other := 0
	if os.Geteuid() == 0 {
		other = 4242
	}
	asOwner(t, res.Dir, other, other)
	err = ForDaemon(cfg, nil)
	if err == nil || !strings.Contains(err.Error(), "failed verification") || !strings.Contains(err.Error(), "is owned by another user") {
		t.Fatalf("daemon accepted a socket in a refused runtime directory: %v", err)
	}
}

func TestForDaemonFailsWhenEveryCandidateIsRefused(t *testing.T) {
	base := shortDir(t)
	cfg := loaded(t, base)
	// Every candidate is a file.
	t.Setenv("TMPDIR", filepath.Join(base, "tmpfile"))
	for _, c := range Candidates(Options{DataDir: cfg.DataDir}) {
		if err := os.MkdirAll(filepath.Dir(c.Dir), 0o700); err != nil {
			if err := os.WriteFile(filepath.Join(base, "tmpfile"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.WriteFile(c.Dir, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	legacy := cfg.Socket.Path
	err := ForDaemon(cfg, nil)
	if !errors.Is(err, ErrNoRuntimeDir) {
		t.Fatalf("err: %v", err)
	}
	if cfg.Socket.Path != legacy || len(cfg.Runtime.Refused) < 3 {
		t.Fatalf("socket %s refused %+v", cfg.Socket.Path, cfg.Runtime.Refused)
	}
	// A client keeps the legacy path then.
	ForClient(cfg)
	if cfg.Socket.Path != legacy {
		t.Fatalf("client socket %s", cfg.Socket.Path)
	}
}

// ARCH-14: a daemon started before the socket moved still serves
// <data_dir>/sxh.sock; clients find it.
func TestClientConnectsToLiveLegacySocket(t *testing.T) {
	base := shortDir(t)
	cfg := loaded(t, base)
	legacy := config.LegacySocketPath(cfg.DataDir)
	newPath := filepath.Join(base, "rt", instanceDir(Options{DataDir: cfg.DataDir}), SocketName)

	// No daemon anywhere: the new path (where one would be started).
	if got := ClientSocket(cfg.DataDir); got != newPath {
		t.Fatalf("no daemon: %s", got)
	}
	// An old daemon listens at the legacy path.
	old := listen(t, legacy)
	if got := ClientSocket(cfg.DataDir); got != legacy {
		t.Fatalf("live legacy daemon: got %s", got)
	}
	c := loaded(t, base)
	ForClient(c)
	if c.Socket.Path != legacy {
		t.Fatalf("ForClient: %s", c.Socket.Path)
	}
	// A daemon at the new path wins.
	listen(t, newPath)
	if got := ClientSocket(cfg.DataDir); got != newPath {
		t.Fatalf("both live: got %s", got)
	}
	_ = old.Close()
}

// A dead legacy socket does not attract clients, and the daemon removes
// it; a live one is never removed.
func TestLegacySocketCleanup(t *testing.T) {
	base := shortDir(t)
	cfg := loaded(t, base)
	legacy := config.LegacySocketPath(cfg.DataDir)

	// A socket file nobody listens on (the listener is closed without
	// unlinking, as after a crash).
	ln := listen(t, legacy).(*net.UnixListener)
	ln.SetUnlinkOnClose(false)
	_ = ln.Close()
	if fi, err := os.Lstat(legacy); err != nil || fi.Mode()&os.ModeSocket == 0 {
		t.Fatalf("no stale socket to test with: %v", err)
	}
	if Live(legacy) {
		t.Fatal("a dead socket counts as live")
	}
	if got := ClientSocket(cfg.DataDir); got == legacy {
		t.Fatal("client chose a dead legacy socket")
	}
	if err := ForDaemon(cfg, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(legacy); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("the dead legacy socket was kept")
	}

	// A live legacy socket and a regular file at that path are kept.
	live := listen(t, legacy)
	removeDeadSocket(legacy)
	if !Live(legacy) {
		t.Fatal("a live socket was removed")
	}
	_ = live.Close()
	_ = os.Remove(legacy)
	if err := os.WriteFile(legacy, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	removeDeadSocket(legacy)
	if _, err := os.Lstat(legacy); err != nil {
		t.Fatal("a regular file was removed")
	}
}

func TestProtectedPaths(t *testing.T) {
	base := shortDir(t)
	cfg := loaded(t, base)
	if err := ForDaemon(cfg, nil); err != nil {
		t.Fatal(err)
	}
	dirs, files, open := ProtectedPaths(cfg)
	if len(open) != 1 || open[0] != filepath.Join(cfg.DataDir, "shell", "output") {
		t.Errorf("open folders: %v", open)
	}
	has := func(list []string, p string) bool {
		for _, v := range list {
			if v == p {
				return true
			}
		}
		return false
	}
	data := cfg.DataDir
	for _, d := range []string{cfg.Runtime.Dir, filepath.Join(data, "run"), filepath.Join(data, "shell"), filepath.Join(data, "procs")} {
		if !has(dirs, d) {
			t.Errorf("dir %s not protected: %v", d, dirs)
		}
	}
	for _, f := range []string{cfg.Socket.Path, config.LegacySocketPath(data), filepath.Join(data, "sxh.pid"), filepath.Join(data, "sxh.db"), filepath.Join(data, "sxh.db-wal"), filepath.Join(data, "sxh.db.lock"), config.HTTPTokenPath(data), filepath.Join(data, "credentials.json")} {
		if !has(files, f) {
			t.Errorf("file %s not protected: %v", f, files)
		}
	}
	// The data directory itself (memory, plans, worktrees) stays writable.
	if has(dirs, data) {
		t.Error("the whole data directory is protected")
	}
	// file-history and sessions are protected-path asks, as Claude Code's
	// (OWN-066), not refused.
	for _, d := range []string{filepath.Join(data, "file-history"), filepath.Join(data, "sessions")} {
		if has(dirs, d) {
			t.Errorf("dir %s still refused", d)
		}
	}
}
