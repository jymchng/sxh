// Package install tests install.sh end to end: the real script, run by
// sh, against an httptest server that serves a fake release.
package install

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func scriptPath(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join("..", "..", "install.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("install.sh: %v", err)
	}
	return p
}

func needTools(t *testing.T, tools ...string) {
	t.Helper()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skipf("install.sh supports linux and darwin, not %s", runtime.GOOS)
	}
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skipf("install.sh supports amd64 and arm64, not %s", runtime.GOARCH)
	}
	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not found: %v", tool, err)
		}
	}
}

// release is a fake GitHub releases site.
type release struct {
	latest string            // tag /latest redirects to
	files  map[string][]byte // "<tag>/<asset>" -> content
	hits   []string
}

func (r *release) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.hits = append(r.hits, req.URL.Path)
	switch {
	case req.URL.Path == "/latest":
		if r.latest == "" {
			http.NotFound(w, req)
			return
		}
		http.Redirect(w, req, "/tag/"+r.latest, http.StatusFound)
	case strings.HasPrefix(req.URL.Path, "/tag/"):
		fmt.Fprintln(w, "release page")
	case strings.HasPrefix(req.URL.Path, "/download/"):
		body, ok := r.files[strings.TrimPrefix(req.URL.Path, "/download/")]
		if !ok {
			http.NotFound(w, req)
			return
		}
		_, _ = w.Write(body)
	default:
		http.NotFound(w, req)
	}
}

func archiveName(version string) string {
	return fmt.Sprintf("sxh_%s_%s_%s", version, runtime.GOOS, runtime.GOARCH)
}

// archive builds the release tarball: <name>/sxh and <name>/sxh-daemon are
// shell scripts that print their name and version.
func archive(t *testing.T, version string, bins ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	name := archiveName(version)
	_ = tw.WriteHeader(&tar.Header{Name: name + "/", Typeflag: tar.TypeDir, Mode: 0o755})
	for _, bin := range bins {
		body := []byte(fmt.Sprintf("#!/bin/sh\necho \"%s %s\"\n", bin, version))
		if err := tw.WriteHeader(&tar.Header{Name: name + "/" + bin, Mode: 0o755, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// publish adds a well-formed release for version to the site.
func (r *release) publish(t *testing.T, version string) {
	t.Helper()
	if r.files == nil {
		r.files = map[string][]byte{}
	}
	tag := "v" + version
	a := archive(t, version, "sxh", "sxh-daemon")
	file := archiveName(version) + ".tar.gz"
	r.files[tag+"/"+file] = a
	r.files[tag+"/checksums.txt"] = []byte(
		"0000000000000000000000000000000000000000000000000000000000000000  sxh_" + version + "_plan9_mips.tar.gz\n" +
			sum(a) + "  " + file + "\n")
}

type result struct {
	out  string
	code int
}

// run executes install.sh with a private HOME and returns its combined
// output. extraEnv entries are "K=V".
func run(t *testing.T, base, home string, extraEnv ...string) result {
	t.Helper()
	cmd := exec.Command("sh", scriptPath(t))
	cmd.Env = append([]string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
		"TMPDIR=" + t.TempDir(),
		"SXH_DOWNLOAD_BASE=" + base,
	}, extraEnv...)
	out, err := cmd.CombinedOutput()
	res := result{out: string(out)}
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("run install.sh: %v", err)
		}
		res.code = ee.ExitCode()
	}
	return res
}

func runBin(t *testing.T, path string) string {
	t.Helper()
	out, err := exec.Command(path).CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", path, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestInstallLatestThenUpgrade(t *testing.T) {
	needTools(t, "sh", "tar", "curl")
	site := &release{latest: "v1.2.3"}
	site.publish(t, "1.2.3")
	srv := httptest.NewServer(site)
	defer srv.Close()
	home := t.TempDir()
	bin := filepath.Join(home, ".local", "bin")

	res := run(t, srv.URL, home)
	if res.code != 0 {
		t.Fatalf("exit %d:\n%s", res.code, res.out)
	}
	if got := runBin(t, filepath.Join(bin, "sxh")); got != "sxh 1.2.3" {
		t.Fatalf("sxh = %q", got)
	}
	if got := runBin(t, filepath.Join(bin, "sxh-daemon")); got != "sxh-daemon 1.2.3" {
		t.Fatalf("sxh-daemon = %q", got)
	}
	for _, want := range []string{"Installing sxh v1.2.3", "is not on your PATH", "cd your/project && sxh", "ANTHROPIC_API_KEY"} {
		if !strings.Contains(res.out, want) {
			t.Errorf("output lacks %q:\n%s", want, res.out)
		}
	}

	// Re-running upgrades in place and leaves nothing else behind.
	site.latest = "v1.3.0"
	site.publish(t, "1.3.0")
	res = run(t, srv.URL, home, "PATH="+bin+":"+os.Getenv("PATH"))
	if res.code != 0 {
		t.Fatalf("upgrade exit %d:\n%s", res.code, res.out)
	}
	if got := runBin(t, filepath.Join(bin, "sxh")); got != "sxh 1.3.0" {
		t.Fatalf("after upgrade sxh = %q", got)
	}
	if strings.Contains(res.out, "is not on your PATH") {
		t.Errorf("PATH hint printed although the directory is on PATH:\n%s", res.out)
	}
	entries, err := os.ReadDir(bin)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if strings.Join(names, ",") != "sxh,sxh-daemon" {
		t.Fatalf("install dir holds %v, want only sxh and sxh-daemon", names)
	}
}

func TestInstallPinnedVersionAndDir(t *testing.T) {
	needTools(t, "sh", "tar", "curl")
	site := &release{latest: "v9.9.9"} // must not be consulted
	site.publish(t, "1.2.3")
	srv := httptest.NewServer(site)
	defer srv.Close()
	home := t.TempDir()
	dir := filepath.Join(t.TempDir(), "custom bin")

	for _, pin := range []string{"1.2.3", "v1.2.3"} {
		res := run(t, srv.URL+"/", home, "SXH_VERSION="+pin, "SXH_INSTALL_DIR="+dir)
		if res.code != 0 {
			t.Fatalf("SXH_VERSION=%s: exit %d:\n%s", pin, res.code, res.out)
		}
		if got := runBin(t, filepath.Join(dir, "sxh")); got != "sxh 1.2.3" {
			t.Fatalf("sxh = %q", got)
		}
	}
	for _, h := range site.hits {
		if h == "/latest" {
			t.Fatalf("a pinned install asked for the latest release: %v", site.hits)
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".local")); err == nil {
		t.Fatal("SXH_INSTALL_DIR was set, but ~/.local was created")
	}
}

func TestInstallChecksumMismatchAborts(t *testing.T) {
	needTools(t, "sh", "tar", "curl")
	site := &release{latest: "v1.2.3"}
	site.publish(t, "1.2.3")
	// The archive is replaced after the checksums were published.
	site.files["v1.2.3/"+archiveName("1.2.3")+".tar.gz"] = archive(t, "6.6.6", "sxh", "sxh-daemon")
	srv := httptest.NewServer(site)
	defer srv.Close()
	home := t.TempDir()

	res := run(t, srv.URL, home)
	if res.code == 0 {
		t.Fatalf("install succeeded despite a checksum mismatch:\n%s", res.out)
	}
	if !strings.Contains(res.out, "checksum mismatch") || !strings.Contains(res.out, "Nothing was installed") {
		t.Fatalf("unclear failure:\n%s", res.out)
	}
	if _, err := os.Stat(filepath.Join(home, ".local", "bin", "sxh")); err == nil {
		t.Fatal("a binary was installed despite the mismatch")
	}
}

func TestInstallRefusesWithoutChecksum(t *testing.T) {
	needTools(t, "sh", "tar", "curl")
	site := &release{latest: "v1.2.3"}
	site.publish(t, "1.2.3")
	delete(site.files, "v1.2.3/checksums.txt")
	srv := httptest.NewServer(site)
	defer srv.Close()
	home := t.TempDir()

	res := run(t, srv.URL, home)
	if res.code == 0 || !strings.Contains(res.out, "no checksum published") {
		t.Fatalf("exit %d:\n%s", res.code, res.out)
	}
	// The per-archive .sha256 file is accepted when checksums.txt is absent.
	a := site.files["v1.2.3/"+archiveName("1.2.3")+".tar.gz"]
	site.files["v1.2.3/"+archiveName("1.2.3")+".tar.gz.sha256"] = []byte(sum(a) + "  " + archiveName("1.2.3") + ".tar.gz\n")
	if res = run(t, srv.URL, home); res.code != 0 {
		t.Fatalf("install with a .sha256 file: exit %d:\n%s", res.code, res.out)
	}
}

func TestInstallIncompleteArchive(t *testing.T) {
	needTools(t, "sh", "tar", "curl")
	site := &release{latest: "v1.2.3", files: map[string][]byte{}}
	a := archive(t, "1.2.3", "sxh") // no sxh-daemon
	file := archiveName("1.2.3") + ".tar.gz"
	site.files["v1.2.3/"+file] = a
	site.files["v1.2.3/checksums.txt"] = []byte(sum(a) + "  " + file + "\n")
	srv := httptest.NewServer(site)
	defer srv.Close()
	home := t.TempDir()

	res := run(t, srv.URL, home)
	if res.code == 0 || !strings.Contains(res.out, "does not contain sxh-daemon") {
		t.Fatalf("exit %d:\n%s", res.code, res.out)
	}
	if _, err := os.Stat(filepath.Join(home, ".local", "bin", "sxh")); err == nil {
		t.Fatal("sxh was installed from an incomplete archive")
	}
}

func TestInstallNoReleaseYet(t *testing.T) {
	needTools(t, "sh", "tar", "curl")
	srv := httptest.NewServer(&release{})
	defer srv.Close()
	res := run(t, srv.URL, t.TempDir())
	if res.code == 0 || !strings.Contains(res.out, "SXH_VERSION") {
		t.Fatalf("exit %d:\n%s", res.code, res.out)
	}
}

// TestInstallUnsupportedPlatform puts a fake uname first on PATH.
func TestInstallUnsupportedPlatform(t *testing.T) {
	needTools(t, "sh", "tar", "curl")
	site := &release{latest: "v1.2.3"}
	site.publish(t, "1.2.3")
	srv := httptest.NewServer(site)
	defer srv.Close()

	for _, tc := range []struct{ sys, machine, want string }{
		{"Plan9", "x86_64", "unsupported operating system: Plan9"},
		{"Linux", "mips", "unsupported architecture: mips"},
	} {
		fake := t.TempDir()
		script := fmt.Sprintf("#!/bin/sh\ncase \"$1\" in -m) echo %s ;; *) echo %s ;; esac\n", tc.machine, tc.sys)
		if err := os.WriteFile(filepath.Join(fake, "uname"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		home := t.TempDir()
		res := run(t, srv.URL, home, "PATH="+fake+":"+os.Getenv("PATH"))
		if res.code == 0 || !strings.Contains(res.out, tc.want) {
			t.Errorf("%s/%s: exit %d:\n%s", tc.sys, tc.machine, res.code, res.out)
		}
		if _, err := os.Stat(filepath.Join(home, ".local")); err == nil {
			t.Errorf("%s/%s: something was installed", tc.sys, tc.machine)
		}
	}
}

// TestInstallShellcheck lints install.sh as POSIX sh when shellcheck is
// installed.
func TestInstallShellcheck(t *testing.T) {
	sc, err := exec.LookPath("shellcheck")
	if err != nil {
		t.Skip("shellcheck is not installed")
	}
	out, err := exec.Command(sc, "--shell=sh", scriptPath(t)).CombinedOutput()
	if err != nil {
		t.Fatalf("shellcheck: %v\n%s", err, out)
	}
}

// TestInstallParsesUnderDash checks the script is accepted by a strict
// POSIX shell when one is installed.
func TestInstallParsesUnderDash(t *testing.T) {
	dash, err := exec.LookPath("dash")
	if err != nil {
		t.Skip("dash is not installed")
	}
	if out, err := exec.Command(dash, "-n", scriptPath(t)).CombinedOutput(); err != nil {
		t.Fatalf("dash -n: %v\n%s", err, out)
	}
}
