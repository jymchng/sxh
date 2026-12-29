// Command parity-run runs the parity scenarios against Claude Code and
// sxh, compares what they did and writes the report. scripts/parity/run.sh
// is the usual way to call it.
//
//	parity-run -cc ~/.local/share/claude/versions/2.1.354 -sxh ./bin/sxh -out /tmp/parity \
//	    -report docs/cc-parity/harness-report.md -golden tests/parity/testdata/golden
//
// -compare-only rebuilds the report from the results of an earlier
// run in -out (after a change to known.json, for example).
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/tests/parity"
)

func main() {
	ccBin := flag.String("cc", defaultCC(), "Claude Code binary")
	sxhBin := flag.String("sxh", "", "sxh binary (sxh-daemon beside it)")
	scenarios := flag.String("scenarios", "tests/parity/scenarios", "scenario directory")
	knownPath := flag.String("known", "tests/parity/known.json", "classified differences")
	out := flag.String("out", "", "directory for the runs' files (default: a new temporary directory)")
	only := flag.String("run", "", "regular expression: only the runs whose id (scenario[/variant].mode) matches")
	reportPath := flag.String("report", "", "markdown report to write")
	jsonPath := flag.String("json", "", "JSON report to write")
	diffsPath := flag.String("diffs", "", "JSON lines file to write every difference to (the report keeps one example per finding)")
	golden := flag.String("golden", "", "directory to write Claude Code's normalized shapes of the CI runs to")
	told := flag.String("told", "", "compare only what the models are told (scenarios of tests/parity/told), and write Claude Code's to this directory")
	parallel := flag.Int("parallel", 3, "runs at a time")
	ccFrom := flag.String("cc-from", "", "take Claude Code's results from this -out directory of an earlier run (linked into -out) and run sxh alone")
	compareOnly := flag.Bool("compare-only", false, "do not run anything: compare the results already in -out")
	flag.Parse()

	scs, err := parity.LoadScenarios(*scenarios)
	check(err)
	known, err := parity.LoadKnown(*knownPath)
	check(err)
	var re *regexp.Regexp
	if *only != "" {
		re = regexp.MustCompile(*only)
	}
	var runs []parity.Run
	for _, s := range scs {
		for _, r := range s.Runs() {
			if re == nil || re.MatchString(r.ID()) {
				runs = append(runs, r)
			}
		}
	}
	if *out == "" {
		*out, err = os.MkdirTemp("", "parity-")
		check(err)
	}
	*out, _ = filepath.Abs(*out)
	fmt.Fprintf(os.Stderr, "parity: %d runs, files in %s\n", len(runs), *out)

	progs := []parity.Program{{Name: parity.ClaudeCode, Bin: abs(*ccBin)}, {Name: parity.Sxh, Bin: abs(*sxhBin)}}
	type pair struct{ cc, sx *parity.Result }
	results := make([]pair, len(runs))
	var wg sync.WaitGroup
	sem := make(chan struct{}, *parallel)
	for i, r := range runs {
		for _, p := range progs {
			wg.Add(1)
			go func(i int, r parity.Run, p parity.Program) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				dir := filepath.Join(*out, p.Name, r.FileID())
				var res *parity.Result
				var err error
				if *ccFrom != "" && p.Name == parity.ClaudeCode {
					from, _ := filepath.Abs(filepath.Join(*ccFrom, p.Name, r.FileID()))
					if err = os.MkdirAll(filepath.Dir(dir), 0o755); err == nil {
						err = os.Symlink(from, dir)
					}
					if err == nil || os.IsExist(err) {
						res, err = load(filepath.Join(dir, "result.json"))
					}
				} else if *compareOnly {
					res, err = load(filepath.Join(dir, "result.json"))
				} else {
					t0 := time.Now()
					res, err = parity.Exec(context.Background(), p, r, dir)
					fmt.Fprintf(os.Stderr, "parity: %-40s %-12s %s\n", r.ID(), p.Name, time.Since(t0).Round(time.Millisecond))
				}
				if err != nil {
					res = &parity.Result{Program: p.Name, Run: r.ID(), Error: err.Error()}
				}
				if p.Name == parity.ClaudeCode {
					results[i].cc = res
				} else {
					results[i].sx = res
				}
			}(i, r, p)
		}
	}
	wg.Wait()

	if *told != "" {
		check(os.MkdirAll(*told, 0o755))
		bad := 0
		for i, r := range runs {
			cc, sx := results[i].cc, results[i].sx
			if cc.Error != "" || sx.Error != "" {
				fmt.Printf("%s: Claude Code %q, sxh %q\n", r.ID(), cc.Error, sx.Error)
				bad++
				continue
			}
			t := parity.ToldOf(cc)
			for _, d := range parity.CompareTold(t, parity.ToldOf(sx)) {
				fmt.Printf("%s: %s\n", r.ID(), d)
				bad++
			}
			file := filepath.Join(*told, r.FileID()+".json")
			if parity.ToldLost(file, t) {
				bad++
				fmt.Fprintf(os.Stderr, "parity: %s: Claude Code asked nothing in this run (as root it refuses to start in bypass mode); the recording is kept\n", r.ID())
				continue
			}
			writeJSON(file, t.Clip())
		}
		fmt.Fprintf(os.Stderr, "parity: %d differences in what the models are told\n", bad)
		return
	}

	rep := &parity.Report{
		Generated: time.Now().UTC().Format("2006-01-02 15:04 UTC"),
		CCVersion: filepath.Base(*ccBin),
		SxhCommit: sxhVersion(*sxhBin),
		Known:     known,
	}
	for i, r := range runs {
		cc, sx := results[i].cc, results[i].sx
		ccs, sxs := parity.ShapeOf(cc, r.Mode), parity.ShapeOf(sx, r.Mode)
		writeJSON(filepath.Join(*out, parity.ClaudeCode, r.FileID(), "shape.json"), ccs)
		writeJSON(filepath.Join(*out, parity.Sxh, r.FileID(), "shape.json"), sxs)
		if *golden != "" && r.CI && cc.Error == "" {
			check(os.MkdirAll(*golden, 0o755))
			writeJSON(filepath.Join(*golden, r.FileID()+".json"), ccs)
		}
		ds := parity.Classify(parity.Compare(ccs, sxs), known)
		rep.Diffs = append(rep.Diffs, ds...)
		rep.Runs = append(rep.Runs, parity.RunSummary{
			Run: r.ID(), Desc: r.Desc, Mode: r.Mode,
			CCExit: cc.ExitCode, SxhExit: sx.ExitCode, CCError: cc.Error, SxhError: sx.Error,
			CCReqs: len(cc.Records), SxhReqs: len(sx.Records), Diffs: len(ds),
			CCScreens: ccs.Screens, SxhScreens: sxs.Screens,
		})
	}
	sort.SliceStable(rep.Diffs, func(i, j int) bool { return rep.Diffs[i].Run < rep.Diffs[j].Run })
	if *jsonPath != "" {
		writeJSON(*jsonPath, rep.Compact())
	}
	if *diffsPath != "" {
		var b strings.Builder
		for _, d := range rep.Diffs {
			line, err := json.Marshal(d)
			check(err)
			b.Write(line)
			b.WriteByte('\n')
		}
		check(os.WriteFile(*diffsPath, []byte(b.String()), 0o644))
	}
	if *reportPath != "" {
		check(os.WriteFile(*reportPath, []byte(rep.Markdown(parity.Intro+parity.Findings)), 0o644))
	}
	unclassified := 0
	for _, d := range rep.Diffs {
		if d.Class == "" {
			unclassified++
		}
	}
	fmt.Fprintf(os.Stderr, "parity: %d differences, %d not classified\n", len(rep.Diffs), unclassified)
}

func load(path string) (*parity.Result, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var r parity.Result
	return &r, json.Unmarshal(b, &r)
}

func sxhVersion(bin string) string {
	home, err := os.MkdirTemp("", "parity-version-")
	if err != nil {
		return "?"
	}
	defer os.RemoveAll(home)
	// Never with the caller's HOME: sxh must not touch the real one.
	cmd := exec.Command(abs(bin), "--version")
	cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin", "XDG_RUNTIME_DIR=" + home}
	out, err := cmd.Output()
	if err != nil {
		return "?"
	}
	return strings.TrimSpace(string(out))
}

func abs(p string) string {
	a, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return a
}

func writeJSON(path string, v any) {
	b, err := json.MarshalIndent(v, "", " ")
	check(err)
	check(os.MkdirAll(filepath.Dir(path), 0o755))
	check(os.WriteFile(path, append(b, '\n'), 0o644))
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "parity-run:", err)
		os.Exit(1)
	}
}

// ccTarget is the Claude Code version sxh follows.
const ccTarget = "2.1.354"

// defaultCC is the first Claude Code binary of the target version found
// where the auto-updater keeps it, or where it was installed beside the
// others by hand.
func defaultCC() string {
	home, _ := os.UserHomeDir()
	cands := []string{
		filepath.Join(home, ".local/share/claude/versions", ccTarget),
		filepath.Join("/root/.local/share/claude/versions", ccTarget),
		filepath.Join(home, ".local/share/claude-versions", ccTarget),
	}
	for _, c := range cands {
		if fi, err := os.Stat(c); err == nil && !fi.IsDir() {
			return c
		}
	}
	return cands[0]
}
