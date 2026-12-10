package cmdline

import (
	"bufio"
	"fmt"
	"io"
	"sort"
	"strings"
)

// OptionSets maps each command path of a tree ("sxh", "sxh auth login")
// to the flags of its options, hidden ones and aliases included; -h and
// --help, which every command has, are left out. Paths in skip (and
// their subcommands) are not walked.
func OptionSets(c *Command, path string, skip ...string) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	skipped := map[string]bool{}
	for _, s := range skip {
		skipped[s] = true
	}
	var walk func(c *Command, path string)
	walk = func(c *Command, path string) {
		if skipped[path] {
			return
		}
		flags := map[string]bool{}
		for _, o := range c.Options {
			for _, part := range strings.Split(o.Flags, ",") {
				f := strings.Fields(part)
				if len(f) > 0 && strings.HasPrefix(f[0], "-") && f[0] != "-h" && f[0] != "--help" {
					flags[f[0]] = true
				}
			}
		}
		out[path] = flags
		for _, sub := range c.Commands {
			walk(sub, path+" "+sub.Name)
		}
	}
	walk(c, path)
	return out
}

// ReadOptionRecord reads a recorded option list: lines "<path>" (a
// command) and "<path>\t<flag>"; # starts a comment. -h and --help are
// left out.
func ReadOptionRecord(r io.Reader) (map[string]map[string]bool, error) {
	out := map[string]map[string]bool{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		path, flag, ok := strings.Cut(line, "\t")
		if path == "" {
			return nil, fmt.Errorf("bad line %q", line)
		}
		if out[path] == nil {
			out[path] = map[string]bool{}
		}
		if ok && flag != "-h" && flag != "--help" {
			out[path][flag] = true
		}
	}
	return out, sc.Err()
}

// CompareOptions lists the differences between a recorded option list
// (want) and a tree's (have) under the command path prefix: missing and
// extra commands and options. allowed exempts an extra command (flag
// "") or option.
func CompareOptions(want, have map[string]map[string]bool, prefix string, allowed func(path, flag string) bool) []string {
	under := func(p string) bool { return p == prefix || strings.HasPrefix(p, prefix+" ") }
	var out []string
	for path, flags := range want {
		if !under(path) {
			continue
		}
		h, ok := have[path]
		if !ok {
			out = append(out, "missing command: "+path)
			continue
		}
		for f := range flags {
			if !h[f] {
				out = append(out, "missing option: "+path+" "+f)
			}
		}
	}
	for path, flags := range have {
		if !under(path) {
			continue
		}
		w, ok := want[path]
		if !ok {
			if !allowed(path, "") {
				out = append(out, "extra command: "+path)
			}
			continue
		}
		for f := range flags {
			if !w[f] && !allowed(path, f) {
				out = append(out, "extra option: "+path+" "+f)
			}
		}
	}
	sort.Strings(out)
	return out
}
