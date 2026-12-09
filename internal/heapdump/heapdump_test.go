package heapdump

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDirDesktopOrHome(t *testing.T) {
	home := t.TempDir()
	want := home
	if runtime.GOOS != "linux" {
		want = filepath.Join(home, "Desktop")
	}
	if got := Dir(home); got != want {
		t.Fatalf("Dir without a Desktop folder = %q, want %q", got, want)
	}
	if err := os.Mkdir(filepath.Join(home, "Desktop"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := Dir(home); got != filepath.Join(home, "Desktop") {
		t.Fatalf("Dir with a Desktop folder = %q", got)
	}
}

func TestWriteProfileAndDiagnostics(t *testing.T) {
	dir := t.TempDir()
	r, err := Write(dir, "sess/1", "sxh", "0.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if r.HeapPath != filepath.Join(dir, "sess_1.heap.pprof") || r.DiagPath != filepath.Join(dir, "sess_1-diagnostics.json") {
		t.Fatalf("paths %q %q", r.HeapPath, r.DiagPath)
	}
	for _, p := range []string{r.HeapPath, r.DiagPath} {
		fi, err := os.Stat(p)
		if err != nil || fi.Size() == 0 {
			t.Fatalf("%s: %v", p, err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode %v, want 0600", p, fi.Mode().Perm())
		}
	}
	raw, _ := os.ReadFile(r.DiagPath)
	var d Diagnostics
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	if d.Process != "sxh" || d.PID != os.Getpid() || d.HeapInuse == 0 || d.Goroutines == 0 || d.HeapPath != r.HeapPath {
		t.Fatalf("diagnostics %+v", d)
	}
}

func TestReport(t *testing.T) {
	d := Diagnostics{RSS: 3 << 30, PeakRSS: 4 << 30, HeapInuse: 2 << 30, StackInuse: 1 << 20}
	got := Report(d)
	want := "RSS 3.00 GB (peak 4.00 GB) — most memory is Go heap (inspect the .pprof)\n" +
		"  Go heap            2.00 GB  in profile\n" +
		"  goroutine stacks   0.00 GB  not in profile\n" +
		"  outside the heap   1.00 GB  not in profile (code/runtime/allocator)\n" +
		"  (no obvious leak indicators)"
	if got != want {
		t.Fatalf("report:\n%s\nwant:\n%s", got, want)
	}
	d = Diagnostics{RSS: 1 << 30, PeakRSS: 1 << 30, HeapInuse: 1 << 20, Leaks: []string{"High memory growth rate: 200.0 MB/hour"}}
	got = Report(d)
	if !strings.Contains(got, "— most memory is outside the Go heap (NOT in the .pprof)") || !strings.HasSuffix(got, "  ⚠ High memory growth rate: 200.0 MB/hour") {
		t.Fatalf("report:\n%s", got)
	}
}
