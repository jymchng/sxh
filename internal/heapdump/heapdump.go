// Package heapdump writes a heap profile of the running process with a
// diagnostics file next to it: sxh's /heapdump (CMD-43), after Claude
// Code 2.1.337's command of that name ("Dump the JS heap to the Desktop;
// on Linux with no Desktop folder, the home directory"). Claude Code
// writes <session>.heapsnapshot and <session>-diagnostics.json and
// reports the memory split with its leak indicators; a Go process has no
// JS heap, so the dump is a pprof heap profile (`go tool pprof`) and the
// split is the Go heap, the goroutine stacks and the rest.
package heapdump

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"strings"
	"time"
)

// Diagnostics is the content of the diagnostics file.
type Diagnostics struct {
	Timestamp     string   `json:"timestamp"`
	Process       string   `json:"process"`
	PID           int      `json:"pid"`
	Version       string   `json:"version,omitempty"`
	GoVersion     string   `json:"go_version"`
	Platform      string   `json:"platform"`
	UptimeSeconds float64  `json:"uptime_seconds"`
	RSS           uint64   `json:"rss"`
	PeakRSS       uint64   `json:"peak_rss"`
	HeapAlloc     uint64   `json:"heap_alloc"`
	HeapInuse     uint64   `json:"heap_inuse"`
	HeapSys       uint64   `json:"heap_sys"`
	HeapObjects   uint64   `json:"heap_objects"`
	StackInuse    uint64   `json:"stack_inuse"`
	Sys           uint64   `json:"sys"`
	NumGC         uint32   `json:"num_gc"`
	Goroutines    int      `json:"goroutines"`
	OpenFDs       int      `json:"open_file_descriptors"`
	GrowthMBHour  float64  `json:"memory_growth_mb_per_hour"`
	Leaks         []string `json:"potential_leaks"`
	Advice        string   `json:"recommendation"`
	HeapPath      string   `json:"heap_profile"`
	TotalAlloc    uint64   `json:"total_alloc"`
	HeapReleased  uint64   `json:"heap_released"`
	GCCPUFraction float64  `json:"gc_cpu_fraction"`
}

// Result is a written dump.
type Result struct {
	HeapPath    string      `json:"heap_path"`
	DiagPath    string      `json:"diag_path"`
	Diagnostics Diagnostics `json:"diagnostics"`
}

var started = time.Now()

// Dir is where a dump goes, as Claude Code places its own: the Desktop
// folder; on Linux with no Desktop folder, the home directory.
func Dir(home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	desktop := filepath.Join(home, "Desktop")
	if runtime.GOOS == "linux" {
		if fi, err := os.Stat(desktop); err != nil || !fi.IsDir() {
			return home
		}
	}
	return desktop
}

// Thresholds of the leak indicators.
const (
	leakGoroutines = 10000
	leakFDs        = 500
	leakGrowthMBH  = 100
)

// Collect reads the process's memory figures.
func Collect(process, version string) Diagnostics {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	rss, peak := rssBytes()
	if rss == 0 {
		rss = ms.Sys - ms.HeapReleased
	}
	if peak < rss {
		peak = rss
	}
	up := time.Since(started)
	d := Diagnostics{
		Timestamp: time.Now().UTC().Format(time.RFC3339), Process: process, PID: os.Getpid(), Version: version,
		GoVersion: runtime.Version(), Platform: runtime.GOOS + "/" + runtime.GOARCH, UptimeSeconds: up.Seconds(),
		RSS: rss, PeakRSS: peak, HeapAlloc: ms.HeapAlloc, HeapInuse: ms.HeapInuse, HeapSys: ms.HeapSys,
		HeapObjects: ms.HeapObjects, StackInuse: ms.StackInuse, Sys: ms.Sys, NumGC: ms.NumGC,
		Goroutines: runtime.NumGoroutine(), OpenFDs: openFDs(), TotalAlloc: ms.TotalAlloc, HeapReleased: ms.HeapReleased,
		GCCPUFraction: ms.GCCPUFraction, Leaks: []string{},
	}
	if h := up.Hours(); h > 0 {
		d.GrowthMBHour = float64(rss) / (1 << 20) / h
	}
	if d.Goroutines > leakGoroutines {
		d.Leaks = append(d.Leaks, fmt.Sprintf("%d goroutines - possible goroutine leak", d.Goroutines))
	}
	if outside(d) > d.HeapInuse {
		d.Leaks = append(d.Leaks, "Memory outside the Go heap > heap - leak may be in stacks, mapped files or the allocator")
	}
	if up > time.Minute && d.GrowthMBHour > leakGrowthMBH {
		d.Leaks = append(d.Leaks, fmt.Sprintf("High memory growth rate: %.1f MB/hour", d.GrowthMBHour))
	}
	if d.OpenFDs > leakFDs {
		d.Leaks = append(d.Leaks, fmt.Sprintf("%d open file descriptors - possible file/socket leak", d.OpenFDs))
	}
	if len(d.Leaks) > 0 {
		d.Advice = fmt.Sprintf("%d potential leak indicator(s) found. See potential_leaks.", len(d.Leaks))
	} else {
		d.Advice = "No obvious leak indicators. Check the heap profile for retained objects."
	}
	return d
}

func outside(d Diagnostics) uint64 {
	in := d.HeapInuse + d.StackInuse
	if d.RSS > in {
		return d.RSS - in
	}
	return 0
}

// Write dumps the heap of this process into dir as <name>.heap.pprof
// with <name>-diagnostics.json. The files are private to the user.
func Write(dir, name, process, version string) (Result, error) {
	name = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == 0 {
			return '_'
		}
		return r
	}, name)
	if name == "" {
		name = fmt.Sprintf("%s-%d", process, os.Getpid())
	}
	d := Collect(process, version)
	heap := filepath.Join(dir, name+".heap.pprof")
	diag := filepath.Join(dir, name+"-diagnostics.json")
	d.HeapPath = heap
	f, err := os.OpenFile(heap, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return Result{}, err
	}
	runtime.GC() // the profile is of the live heap
	err = pprof.Lookup("heap").WriteTo(f, 0)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(heap)
		return Result{}, err
	}
	raw, _ := json.MarshalIndent(d, "", "  ")
	if err := os.WriteFile(diag, append(raw, '\n'), 0o600); err != nil {
		return Result{}, err
	}
	return Result{HeapPath: heap, DiagPath: diag, Diagnostics: d}, nil
}

func gb(n uint64) string { return fmt.Sprintf("%.2f GB", float64(n)/(1<<30)) }

// Report is the memory split of a dump, in the form of Claude Code's:
//
//	RSS 0.12 GB (peak 0.12 GB) — most memory is outside the Go heap (NOT in the .pprof)
//	  Go heap           0.01 GB  in profile
//	  goroutine stacks  0.00 GB  not in profile
//	  outside the heap  0.11 GB  not in profile (code/runtime/allocator)
//	  (no obvious leak indicators)
func Report(d Diagnostics) string {
	out := outside(d)
	where := "— most memory is outside the Go heap (NOT in the .pprof)"
	if d.HeapInuse > out+d.StackInuse {
		where = "— most memory is Go heap (inspect the .pprof)"
	}
	lines := []string{
		fmt.Sprintf("RSS %s (peak %s) %s", gb(d.RSS), gb(d.PeakRSS), where),
		fmt.Sprintf("  Go heap           %8s  in profile", gb(d.HeapInuse)),
		fmt.Sprintf("  goroutine stacks  %8s  not in profile", gb(d.StackInuse)),
		fmt.Sprintf("  outside the heap  %8s  not in profile (code/runtime/allocator)", gb(out)),
	}
	if len(d.Leaks) == 0 {
		lines = append(lines, "  (no obvious leak indicators)")
	}
	for _, l := range d.Leaks {
		lines = append(lines, "  ⚠ "+l)
	}
	return strings.Join(lines, "\n")
}

// Advice is the closing line of /heapdump.
const Advice = "Open a .pprof file with `go tool pprof` to inspect what holds the memory."
