package devprof

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// PERF-GUARD-06: SXH_CPUPROFILE and SXH_TRACE write a profile and a
// trace of the run; the variables are removed so child processes do not
// write the same files; unset, nothing is written.
func TestStartWritesProfileAndTrace(t *testing.T) {
	dir := t.TempDir()
	cpu, tr := filepath.Join(dir, "cpu.prof"), filepath.Join(dir, "trace.out")
	t.Setenv(EnvCPUProfile, cpu)
	t.Setenv(EnvTrace, tr)
	var errw bytes.Buffer
	Start(&errw)
	if _, ok := os.LookupEnv(EnvCPUProfile); ok {
		t.Error("SXH_CPUPROFILE is still set")
	}
	if _, ok := os.LookupEnv(EnvTrace); ok {
		t.Error("SXH_TRACE is still set")
	}
	x := 0
	for i := 0; i < 1e6; i++ {
		x += i
	}
	_ = x
	Stop()
	Stop() // twice is fine
	for _, p := range []string{cpu, tr} {
		if st, err := os.Stat(p); err != nil || st.Size() == 0 {
			t.Errorf("%s: %v", p, err)
		}
	}
	if errw.Len() != 0 {
		t.Errorf("stderr %q", errw.String())
	}
	// Unset: nothing.
	Start(&errw)
	Stop()
	if errw.Len() != 0 {
		t.Errorf("stderr %q", errw.String())
	}
	// An unwritable path is reported, not fatal.
	t.Setenv(EnvCPUProfile, filepath.Join(dir, "missing", "cpu.prof"))
	Start(&errw)
	Stop()
	if !bytes.Contains(errw.Bytes(), []byte(EnvCPUProfile)) {
		t.Errorf("stderr %q", errw.String())
	}
}

// PERF-GUARD-06: the daemon's opt-in profile socket is owner-only and
// serves the named profiles.
func TestServeOnUnixSocket(t *testing.T) {
	dir, err := os.MkdirTemp("", "sxp")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "pprof.sock")
	if err := Serve("relative.sock"); err == nil {
		t.Fatal("a relative path was accepted")
	}
	if err := Serve(sock); err != nil {
		t.Fatal(err)
	}
	defer Stop()
	st, err := os.Stat(sock)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode %v %v", st.Mode(), err)
	}
	c := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}}}
	for path, want := range map[string]int{"/debug/pprof/goroutine?debug=1": 200, "/debug/pprof/heap": 200,
		"/debug/pprof/profile?seconds=1": 200, "/debug/pprof/nothing": 404} {
		resp, err := c.Get("http://sxh" + path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != want || (want == 200 && len(body) == 0) {
			t.Errorf("%s: %d, %d bytes", path, resp.StatusCode, len(body))
		}
	}
}
