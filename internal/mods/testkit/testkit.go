// Package testkit is `sxh plugin test` (Claude Code's `claude plugin
// test`): it runs every *.test.ts / *.test.tsx file of a mod against
// its hooks module with the claude-code/testing kit and prints bun's
// test reporter format.
package testkit

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/mods/host"
	"github.com/sxh-io/sxh/internal/plugins"
)

// Run tests the mod in dir and returns the exit status.
func Run(ctx context.Context, dir string, stdout, stderr io.Writer) int {
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	// Claude Code 2.1.339 (live): a folder with no hooks module, plugin
	// or not, says so on stderr and exits 1.
	noModule := func() int {
		fmt.Fprintf(stderr, "sxh plugin test: %s: no hooks module to load; there is no hooks/hooks.json naming one in \"modules\"\n", abs)
		return 1
	}
	p, err := plugins.Load(abs, "session")
	if err != nil {
		if _, serr := os.Stat(filepath.Join(abs, "hooks", "hooks.json")); serr != nil {
			return noModule()
		}
		fmt.Fprintf(stderr, "sxh plugin test: %v\n", err)
		return 1
	}
	refs, probs := plugins.ModuleRefs([]*plugins.Plugin{p}, plugins.ModulePluginDir, false)
	if len(probs) > 0 {
		fmt.Fprintf(stderr, "sxh plugin test: %s\n", probs[0].Message)
		return 1
	}
	if len(refs) == 0 {
		return noModule()
	}
	spec := host.SpecFrom(refs[0], "user")
	spec.HotReload = false
	if opts, err := plugins.ModuleOptions(p, nil); err == nil {
		spec.Options = opts
	}
	files := testFiles(abs)
	fmt.Fprintf(stdout, "Testing the mod in %s\n\n", abs)
	start := time.Now()
	pass, fail := 0, 0
	for _, f := range files {
		rel, _ := filepath.Rel(abs, f)
		fmt.Fprintf(stdout, "%s:\n", filepath.ToSlash(rel))
		_, err := host.RunTestFile(ctx, spec, f, func(r host.TestResult) {
			if r.Pass {
				pass++
				fmt.Fprintf(stdout, "(pass) %s [%s]\n", r.Name, ms(r.Duration))
				return
			}
			fail++
			fmt.Fprintf(stdout, "(fail) %s [%s]\n", r.Name, ms(r.Duration))
			for _, l := range strings.Split(failureText(r.Failure), "\n") {
				fmt.Fprintf(stdout, "  %s\n", l)
			}
		})
		if err != nil {
			fail++
			fmt.Fprintf(stdout, "(fail) %s\n", filepath.ToSlash(rel))
			for _, l := range strings.Split(failureText(err.Error()), "\n") {
				fmt.Fprintf(stdout, "  %s\n", l)
			}
		}
		fmt.Fprintln(stdout)
	}
	fmt.Fprintf(stdout, " %d pass\n %d fail\n", pass, fail)
	fmt.Fprintf(stdout, "Ran %d test%s across %d file%s. [%.2fs]\n", pass+fail, plural(pass+fail), len(files), plural(len(files)), time.Since(start).Seconds())
	if fail > 0 || len(files) == 0 {
		return 1
	}
	return 0
}

func ms(d time.Duration) string { return fmt.Sprintf("%.2fms", float64(d.Microseconds())/1000) }

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// failureText drops stack lines from an error text.
func failureText(s string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(l); strings.HasPrefix(t, "at ") {
			continue
		}
		out = append(out, l)
	}
	return strings.TrimRight(strings.Join(out, "\n"), "\n")
}

// testFiles lists every *.test.ts(x) of the plugin, sorted.
func testFiles(root string) []string {
	var out []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if n := d.Name(); p != root && (n == "node_modules" || n == ".git" || strings.HasPrefix(n, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		n := d.Name()
		for _, suf := range []string{".test.ts", ".test.tsx", ".test.js", ".test.jsx", ".test.mts", ".test.mjs"} {
			if strings.HasSuffix(n, suf) {
				out = append(out, p)
				break
			}
		}
		return nil
	})
	sort.Strings(out)
	return out
}
