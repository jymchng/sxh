// Package devprof holds the field-profiling switches of sxh and
// sxh-daemon (PERF-GUARD-06, docs/troubleshooting.md "Attach a profile
// to a lag report"):
//
//   - SXH_CPUPROFILE=<file>: a CPU profile of the whole run (go tool pprof);
//   - SXH_TRACE=<file>: an execution trace of the whole run (go tool trace);
//   - SXH_PPROF_SOCKET=<path> (sxh-daemon only, off by default): the
//     daemon serves its profiles on a Unix socket only its user can open.
//
// Unset, nothing changes. The variables are removed from the process's
// environment when read, so the processes it starts (the daemon an sxh
// autostarts, background shells, a restart) do not write the same files.
package devprof

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"runtime/trace"
	"strconv"
	"sync"
	"time"
)

// The switches.
const (
	EnvCPUProfile  = "SXH_CPUPROFILE"
	EnvTrace       = "SXH_TRACE"
	EnvPprofSocket = "SXH_PPROF_SOCKET"
)

var (
	mu    sync.Mutex
	stops []func()
)

// Start starts the CPU profile and the trace the environment asks for
// (problems are reported on errw and do not stop the program). Stop
// ends them.
func Start(errw io.Writer) {
	if path := take(EnvCPUProfile); path != "" {
		if f, err := os.Create(path); err != nil {
			fmt.Fprintf(errw, "%s: %v\n", EnvCPUProfile, err)
		} else if err := pprof.StartCPUProfile(f); err != nil {
			_ = f.Close()
			fmt.Fprintf(errw, "%s: %v\n", EnvCPUProfile, err)
		} else {
			add(func() { pprof.StopCPUProfile(); _ = f.Close() })
		}
	}
	if path := take(EnvTrace); path != "" {
		if f, err := os.Create(path); err != nil {
			fmt.Fprintf(errw, "%s: %v\n", EnvTrace, err)
		} else if err := trace.Start(f); err != nil {
			_ = f.Close()
			fmt.Fprintf(errw, "%s: %v\n", EnvTrace, err)
		} else {
			add(func() { trace.Stop(); _ = f.Close() })
		}
	}
}

// Stop ends what Start and Serve started and writes the files out. It is
// safe to call more than once.
func Stop() {
	mu.Lock()
	fs := stops
	stops = nil
	mu.Unlock()
	for i := len(fs) - 1; i >= 0; i-- {
		fs[i]()
	}
}

func add(f func()) {
	mu.Lock()
	stops = append(stops, f)
	mu.Unlock()
}

func take(name string) string {
	v := os.Getenv(name)
	_ = os.Unsetenv(name)
	return v
}

// PprofSocket is the socket path the environment asks the daemon to
// serve its profiles on ("" = off), removed from the environment.
func PprofSocket() string { return take(EnvPprofSocket) }

// Serve serves the profiles on a Unix socket at path (an absolute path;
// the socket is made 0600, an existing socket file is replaced):
//
//	GET /debug/pprof/profile?seconds=N   CPU profile (default 30 s)
//	GET /debug/pprof/trace?seconds=N     execution trace (default 5 s)
//	GET /debug/pprof/<name>?debug=N      heap, allocs, goroutine, block,
//	                                     mutex, threadcreate
//
// It uses no global HTTP handler (net/http/pprof registers on the
// default mux, which nothing in sxh-daemon may expose). Stop closes it.
func Serve(path string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("%s: %q is not an absolute path", EnvPprofSocket, path)
	}
	if st, err := os.Lstat(path); err == nil {
		if st.Mode()&os.ModeSocket == 0 {
			return fmt.Errorf("%s: %s exists and is not a socket", EnvPprofSocket, path)
		}
		_ = os.Remove(path)
	}
	// Connecting needs write permission on the socket: with the usual
	// umask nobody else has it from the start, and the mode is narrowed
	// to the owner at once.
	ln, err := net.Listen("unix", path)
	if err != nil {
		return fmt.Errorf("%s: %w", EnvPprofSocket, err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return fmt.Errorf("%s: %w", EnvPprofSocket, err)
	}
	srv := &http.Server{Handler: Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	add(func() { _ = srv.Close(); _ = os.Remove(path) })
	return nil
}

// Handler serves the profiles (see Serve).
func Handler() http.Handler {
	mux := http.NewServeMux()
	seconds := func(r *http.Request, def int) time.Duration {
		if n, err := strconv.Atoi(r.URL.Query().Get("seconds")); err == nil && n > 0 && n <= 600 {
			return time.Duration(n) * time.Second
		}
		return time.Duration(def) * time.Second
	}
	mux.HandleFunc("/debug/pprof/profile", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		if err := pprof.StartCPUProfile(w); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		sleep(r, seconds(r, 30))
		pprof.StopCPUProfile()
	})
	mux.HandleFunc("/debug/pprof/trace", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		if err := trace.Start(w); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		sleep(r, seconds(r, 5))
		trace.Stop()
	})
	mux.HandleFunc("/debug/pprof/", func(w http.ResponseWriter, r *http.Request) {
		name := filepath.Base(r.URL.Path)
		p := pprof.Lookup(name)
		if p == nil {
			var names []string
			for _, q := range pprof.Profiles() {
				names = append(names, q.Name())
			}
			http.Error(w, fmt.Sprintf("unknown profile %q; profiles: profile, trace, %v", name, names), http.StatusNotFound)
			return
		}
		debug, _ := strconv.Atoi(r.URL.Query().Get("debug"))
		if name == "heap" && r.URL.Query().Get("gc") != "" {
			runtime.GC()
		}
		if debug == 0 {
			w.Header().Set("Content-Type", "application/octet-stream")
		} else {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		}
		_ = p.WriteTo(w, debug)
	})
	return mux
}

func sleep(r *http.Request, d time.Duration) {
	select {
	case <-time.After(d):
	case <-r.Context().Done():
	}
}
