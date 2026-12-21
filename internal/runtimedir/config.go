package runtimedir

import (
	"fmt"
	"github.com/sxh-io/sxh/internal/credstore"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/sxh-io/sxh/internal/config"
)

// ForDaemon settles the socket path of a daemon and records the choice in
// cfg.Runtime.
//
// Without a configured socket path it resolves the runtime directory
// (see Resolve), logs every refused candidate, and puts the socket there;
// the error is ErrNoRuntimeDir when no candidate is usable.
//
// A configured path is kept as it is. When it lies in one of the
// candidate directories (the TUI passes --socket with the path it
// resolved) that directory is verified like a default and a refused one
// is an error: the daemon never listens in a directory that failed.
func ForDaemon(cfg *config.Config, log *slog.Logger) error {
	o := Options{DataDir: cfg.DataDir}
	if !cfg.SocketDefault && !inCandidate(cfg.Socket.Path, o) {
		cfg.Runtime = config.RuntimeInfo{Dir: filepath.Dir(cfg.Socket.Path), Source: SourceExplicit}
		return nil
	}
	res, err := Resolve(o)
	cfg.Runtime = info(res)
	if cfg.SocketDefault {
		logRefusals(log, res)
		if err != nil {
			return err
		}
		cfg.Socket.Path = res.Socket
		removeDeadSocket(config.LegacySocketPath(cfg.DataDir))
		return nil
	}
	// A configured path inside a candidate directory.
	dir := filepath.Dir(filepath.Clean(cfg.Socket.Path))
	for _, r := range res.Refused {
		if r.Dir == dir {
			return fmt.Errorf("socket %s is in a runtime directory that failed verification: %s", cfg.Socket.Path, r.Message())
		}
	}
	if res.Dir != dir {
		// A later candidate than the one in use: verify it on its own.
		if ref := Vet(dir); ref != nil {
			return fmt.Errorf("socket %s is in a runtime directory that failed verification: %s", cfg.Socket.Path, ref.Message())
		}
		cfg.Runtime.Dir, cfg.Runtime.Source = dir, sourceOf(dir, o)
		return nil
	}
	logRefusals(log, res)
	return nil
}

// ForClient settles the socket path a client connects to. A configured
// path is kept. Otherwise it is the socket in the runtime directory,
// unless nothing listens there and a daemon answers at the legacy path
// <data_dir>/sxh.sock (a daemon started before the socket moved): then
// the client uses that one. With no usable runtime directory the legacy
// path is kept.
func ForClient(cfg *config.Config) {
	if !cfg.SocketDefault {
		return
	}
	cfg.Socket.Path = ClientSocket(cfg.DataDir)
}

// ClientSocket is ForClient for a bare data directory.
func ClientSocket(dataDir string) string {
	legacy := config.LegacySocketPath(dataDir)
	res, err := Resolve(Options{DataDir: dataDir})
	if err != nil {
		return legacy
	}
	if !Live(res.Socket) && Live(legacy) {
		return legacy
	}
	return res.Socket
}

// Live reports whether something accepts connections on the Unix socket
// at path.
func Live(path string) bool {
	fi, err := os.Lstat(path)
	if err != nil || fi.Mode()&os.ModeSocket == 0 {
		return false
	}
	c, err := net.DialTimeout("unix", path, 500*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// removeDeadSocket deletes a socket file nobody listens on. A live
// socket and anything that is not a socket are left alone.
func removeDeadSocket(path string) {
	fi, err := os.Lstat(path)
	if err != nil || fi.Mode()&os.ModeSocket == 0 || Live(path) {
		return
	}
	_ = os.Remove(path)
}

// Cleanup removes the daemon's own subfolder of the runtime directory
// when it is empty (after the socket is gone). Explicit socket
// directories and <data_dir>/run are kept.
func Cleanup(cfg *config.Config) {
	switch cfg.Runtime.Source {
	case SourceEnv, SourceXDG, SourceTemp:
		_ = os.Remove(cfg.Runtime.Dir) // fails, harmlessly, when not empty
	}
}

// ProtectedPaths lists what the model's tools must never write, in any
// mode: the runtime directories and the daemon's own state in the data
// directory (PERM-20). Directories cover everything below them, except
// the open folders: <data_dir>/shell/output holds command output saved
// for the model by earlier versions, which it may read, trim and delete.
// These match what Claude Code 2.1.346 refuses in every mode (its
// daemon/, jobs/, shell-snapshots/, session-env/ and sign-in tokens):
// the run directory, socket, pid and procs/ (≈ daemon/ and jobs/),
// shell-snapshots, session-env, .credentials.json and the stored API
// keys; the database, daemon.log and http.token have no Claude Code
// counterpart but are the same kind (the daemon acts on them without
// asking). file-history, sessions and ~/.sxh.json are not here: as
// Claude Code's file-history, sessions and ~/.claude.json they are
// protected-path asks (OWN-066).
func ProtectedPaths(cfg *config.Config) (dirs, files, open []string) {
	data := cfg.DataDir
	dirs = []string{filepath.Join(data, "run"), filepath.Join(data, "shell"), filepath.Join(data, "procs"),
		filepath.Join(data, sxhhome.ShellSnapshotsDir), filepath.Join(data, sxhhome.SessionEnvDir),
		// The rm guard: a script there would run in place of rm
		// (shellenv/rmguard.go, Claude Code 2.1.347).
		filepath.Join(data, "rm-guard")}
	if cfg.Runtime.Dir != "" && cfg.Runtime.Source != SourceExplicit {
		dirs = append(dirs, cfg.Runtime.Dir)
	}
	files = []string{
		cfg.Socket.Path, config.LegacySocketPath(data),
		config.PIDPath(cfg.Socket.Path), config.SessionKeysPath(cfg.Socket.Path), config.LegacyPIDPath(data), filepath.Join(data, sxhhome.DaemonLogFile),
		config.HTTPTokenPath(data), filepath.Join(data, sxhhome.CredentialsFile),
	}
	// The API keys of `sxh auth set` and the salt of their ids (AUTH-01):
	// written by `sxh auth` only, as Claude Code's sign-in tokens.
	files = append(files, credstore.SecretPaths(data)...)
	if db := cfg.Database.Path; db != "" {
		files = append(files, db, db+"-wal", db+"-shm", db+"-journal", db+".lock")
	}
	return dirs, files, []string{filepath.Join(data, "shell", "output")}
}

func inCandidate(socket string, o Options) bool {
	return sourceOf(filepath.Dir(filepath.Clean(socket)), o) != ""
}

func sourceOf(dir string, o Options) string {
	for _, c := range Candidates(o) {
		if c.Dir == dir {
			return c.Source
		}
	}
	return ""
}

func info(res Result) config.RuntimeInfo {
	ri := config.RuntimeInfo{Dir: res.Dir, Source: res.Source}
	for _, r := range res.Refused {
		ri.Refused = append(ri.Refused, config.RuntimeRefusal{Dir: r.Dir, Source: r.Source, Reason: r.Message()})
	}
	return ri
}

func logRefusals(log *slog.Logger, res Result) {
	if log == nil {
		return
	}
	for _, r := range res.Refused {
		next := "no candidate is left"
		if res.Dir != "" {
			next = "using " + res.Dir
		}
		log.Warn("runtime directory refused: "+r.Message(),
			"dir", r.Dir, "source", r.Source, "kind", r.Kind, "next", next)
	}
}
