//go:build linux

package sandbox

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The helper runs inside the sandbox (this test binary, re-executed).
func init() {
	if os.Getenv("SXH_SANDBOX_TEST_HELPER") == "" {
		return
	}
	switch os.Args[1] {
	case "dial": // dial <addr>: a direct TCP connection
		c, err := net.DialTimeout("tcp", os.Args[2], 3*time.Second)
		if err != nil {
			fmt.Println("dial failed:", err)
			os.Exit(0)
		}
		c.Close()
		fmt.Println("dial ok")
	case "unix": // unix <path>: connect to a Unix socket; then a socketpair
		c, err := net.DialTimeout("unix", os.Args[2], 3*time.Second)
		if err != nil {
			fmt.Println("unix failed:", err)
		} else {
			c.Close()
			fmt.Println("unix ok")
		}
		if _, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0); err != nil {
			fmt.Println("socketpair failed:", err)
		} else {
			fmt.Println("socketpair ok")
		}
	case "get": // get <url>: through HTTP_PROXY (set explicitly: Go never proxies loopback URLs from the environment)
		pu, err := url.Parse(os.Getenv("HTTP_PROXY"))
		if err != nil || pu.Host == "" {
			fmt.Println("no HTTP_PROXY")
			os.Exit(0)
		}
		c := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(pu)}}
		resp, err := c.Get(os.Args[2])
		if err != nil {
			fmt.Println("get failed:", err)
			os.Exit(0)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		fmt.Printf("status %d %s\n", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	os.Exit(0)
}

func backendOrSkip(t *testing.T) *Backend {
	t.Helper()
	b := New(context.Background(), Options{})
	if !b.Available() {
		t.Skipf("bubblewrap sandbox not available here: %v", b.Status().Errors)
	}
	return b
}

func run(t *testing.T, w Wrapped, env ...string) (string, error) {
	t.Helper()
	cmd := exec.Command(w.Argv[0], w.Argv[1:]...)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestStatusReportsDependencies(t *testing.T) {
	st := New(context.Background(), Options{BwrapPath: "/nonexistent/bwrap"}).Status()
	if st.Available || len(st.Errors) == 0 {
		t.Fatalf("status with a missing bwrap: %+v", st)
	}
	if m := st.Missing(); len(m) != 1 || m[0] != "bwrap" {
		t.Fatalf("missing = %v", m)
	}
	var names []string
	for _, d := range st.Dependencies {
		names = append(names, d.Name)
	}
	if strings.Join(names, ",") != "bwrap,socat" {
		t.Fatalf("dependencies = %v", names)
	}
}

func TestBubblewrapConfinesWrites(t *testing.T) {
	b := backendOrSkip(t)
	base := t.TempDir()
	root := filepath.Join(base, "root")
	outside := filepath.Join(base, "outside")
	hidden := filepath.Join(base, "hidden")
	for _, d := range []string{root, outside, hidden, filepath.Join(root, ".sxh")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(hidden, "secret"), []byte("s3cret"), 0o600); err != nil {
		t.Fatal(err)
	}
	guard := filepath.Join(root, ".claude")
	script := strings.Join([]string{
		"echo ok > " + root + "/written && echo root-write-ok",
		"echo x > " + outside + "/f 2>/dev/null || echo outside-write-refused",
		"echo x > " + root + "/.sxh/settings.json 2>/dev/null || echo protected-write-refused",
		"mkdir " + guard + "/agents 2>/dev/null || echo guard-refused",
		"cat " + hidden + "/secret 2>/dev/null || echo hidden-unreadable",
	}, "; ")
	w, err := b.Wrap(Spec{
		Argv: []string{"/bin/sh", "-c", script}, WriteDirs: []string{root},
		ReadOnly: []string{filepath.Join(root, ".sxh")}, GuardDirs: []string{guard}, HideDirs: []string{hidden},
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := run(t, w)
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for _, want := range []string{"root-write-ok", "outside-write-refused", "protected-write-refused", "guard-refused", "hidden-unreadable"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "s3cret") {
		t.Errorf("hidden file read: %s", out)
	}
	if _, err := os.Stat(filepath.Join(root, "written")); err != nil {
		t.Errorf("write inside the root did not land on the host: %v", err)
	}
	RemoveGuards(w.Guards)
	if _, err := os.Stat(guard); !os.IsNotExist(err) {
		t.Errorf("guard mount point left behind: %v", err)
	}
}

func TestBubblewrapHasNoNetwork(t *testing.T) {
	b := backendOrSkip(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	self, _ := os.Executable()
	w, err := b.Wrap(Spec{Argv: []string{self, "dial", ln.Addr().String()}})
	if err != nil {
		t.Fatal(err)
	}
	out, _ := run(t, w, "SXH_SANDBOX_TEST_HELPER=1")
	if !strings.Contains(out, "dial failed") {
		t.Fatalf("a sandboxed command reached the host's loopback: %s", out)
	}
}

func TestBubblewrapProxyBridge(t *testing.T) {
	b := backendOrSkip(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "from-upstream")
	}))
	defer upstream.Close()
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(upstream.URL, "http://"))

	sockDir, err := os.MkdirTemp("", "sxhsb")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(sockDir)
	p := NewProxy(func() ([]string, []string) { return []string{"127.0.0.1"}, nil })
	defer p.Close()
	sock := filepath.Join(sockDir, "p.sock")
	if err := p.ListenUnix(sock); err != nil {
		t.Fatal(err)
	}
	self, _ := os.Executable()
	for _, c := range []struct{ url, want string }{
		{"http://127.0.0.1:" + port + "/", "status 200 from-upstream"},
		{"http://localhost:" + port + "/", "status 403"},
	} {
		spec := Spec{Argv: []string{self, "get", c.url}, ProxySocket: sock}
		w, err := b.Wrap(spec)
		if err != nil {
			t.Fatal(err)
		}
		out, err := run(t, w, append(b.Env(spec), "SXH_SANDBOX_TEST_HELPER=1")...)
		if err != nil || !strings.Contains(out, c.want) {
			t.Fatalf("%s: want %q, got %v: %s", c.url, c.want, err, out)
		}
	}
	if got := p.Blocked(); len(got) != 1 || got[0].Host != "localhost" {
		t.Fatalf("blocked = %+v", got)
	}
}

func TestBubblewrapRefusesUnixSockets(t *testing.T) {
	b := backendOrSkip(t)
	if !b.impl.(*bubblewrap).seccomp {
		t.Skipf("no seccomp filter here: %v", b.Status().Warnings)
	}
	dir, err := os.MkdirTemp("", "sxhsb")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	self, _ := os.Executable()
	w, err := b.Wrap(Spec{Argv: []string{self, "unix", sock}})
	if err != nil {
		t.Fatal(err)
	}
	out, _ := run(t, w, "SXH_SANDBOX_TEST_HELPER=1")
	if !strings.Contains(out, "unix failed") || !strings.Contains(out, "operation not permitted") || !strings.Contains(out, "socketpair ok") {
		t.Fatalf("Unix sockets inside the sandbox: %s", out)
	}
	// Outside the sandbox the same helper connects (the socket works).
	cmd := exec.Command(self, "unix", sock)
	cmd.Env = append(os.Environ(), "SXH_SANDBOX_TEST_HELPER=1")
	if o, _ := cmd.CombinedOutput(); !strings.Contains(string(o), "unix ok") {
		t.Fatalf("control run: %s", o)
	}
}

func TestSeccompProgramShape(t *testing.T) {
	a, ok := archFilter()
	if !ok {
		t.Skip("no filter for this architecture")
	}
	p := seccompProgram(a)
	if p[len(p)-2].K != 0x7fff0000 || p[len(p)-1].K&0xffff0000 != 0x00050000 {
		t.Fatalf("program must end with allow, deny: %+v", p[len(p)-2:])
	}
	for i, ins := range p {
		if ins.Code&0x07 == 0x05 && (i+1+int(ins.Jt) >= len(p) || i+1+int(ins.Jf) >= len(p)) {
			t.Fatalf("jump out of the program at %d: %+v", i, ins)
		}
	}
}

// Claude Code 2.1.354 (D354-19): a closed path inside a writable folder
// stays closed when a read-only path lies in it, and the folders above it
// cannot be moved away.
func TestBubblewrapClosedPathStays(t *testing.T) {
	b := backendOrSkip(t)
	root := t.TempDir()
	mid := filepath.Join(root, "mid")
	closed := filepath.Join(mid, "closed")
	kept := filepath.Join(closed, "kept")
	if err := os.MkdirAll(kept, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(kept, "f"), []byte("SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	w, err := b.Wrap(Spec{
		Argv:      []string{"/bin/sh", "-c", "cat " + kept + "/f; mv " + mid + " " + root + "/away; echo ok > " + mid + "/new; echo ran"},
		WriteDirs: []string{root}, DenyRead: []string{closed}, ReadOnly: []string{kept}, PinDirs: []string{mid},
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := run(t, w)
	if err != nil || !strings.Contains(out, "ran") || strings.Contains(out, "SECRET") {
		t.Fatalf("%v: %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(kept, "f")); err != nil {
		t.Fatalf("the folder above the closed path moved: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(mid, "new")); err != nil {
		t.Fatalf("the folder above the closed path is not writable: %v\n%s", err, out)
	}
}
