// Package secrets is the scan behind plugin-authoring's
// mcp__plugin-authoring__scan_secrets tool (Claude Code 2.1.341): it
// reads every file of a mod's folder, except .git, for known key and
// token formats and reports which files may hold one and what kind,
// never the value.
package secrets

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Kind is one known format, named as Claude Code names it.
type Kind struct {
	Name string
	re   *regexp.Regexp
}

// Kinds are the formats, with Claude Code 2.1.341's names (checked live,
// 2026-12-10).
var Kinds = []Kind{
	{"Anthropic Key", regexp.MustCompile(`sk-ant-(?:api03|admin01)-[a-zA-Z0-9_\-]{93}AA`)},
	{"AWS Access Token", regexp.MustCompile(`\b(?:A3T[A-Z0-9]|AKIA|ASIA|ABIA|ACCA)[A-Z2-7]{16}\b`)},
	{"DigitalOcean PAT", regexp.MustCompile(`\bdop_v1_[a-f0-9]{64}\b`)},
	{"GitHub Fine Grained PAT", regexp.MustCompile(`github_pat_\w{82}`)},
	{"GitHub PAT", regexp.MustCompile(`ghp_[0-9a-zA-Z]{36}`)},
	{"GitHub OAuth", regexp.MustCompile(`gho_[0-9a-zA-Z]{36}`)},
	{"GitHub App Token", regexp.MustCompile(`(?:ghu|ghs)_[0-9a-zA-Z]{36}`)},
	{"GitHub Refresh Token", regexp.MustCompile(`ghr_[0-9a-zA-Z]{36}`)},
	{"GitLab PAT", regexp.MustCompile(`glpat-[\w-]{20}`)},
	{"GCP API Key", regexp.MustCompile(`\bAIza[\w-]{35}\b`)},
	{"HuggingFace Access Token", regexp.MustCompile(`\bhf_[a-zA-Z]{34}\b`)},
	{"NPM Access Token", regexp.MustCompile(`\bnpm_[a-zA-Z0-9]{36}\b`)},
	{"OpenAI API Key", regexp.MustCompile(`\bsk-(?:proj|svcacct|admin)-[A-Za-z0-9_-]{20,}T3BlbkFJ[A-Za-z0-9_-]{20,}|\bsk-[a-zA-Z0-9]{20}T3BlbkFJ[a-zA-Z0-9]{20}\b`)},
	{"Private Key", regexp.MustCompile(`-----BEGIN[ A-Z0-9_-]{0,100}PRIVATE KEY(?: BLOCK)?-----[\s\S-]{64,}?-----END[ A-Z0-9_-]{0,100}PRIVATE KEY(?: BLOCK)?-----`)},
	{"SendGrid API Token", regexp.MustCompile(`\bSG\.[a-zA-Z0-9=_\-.]{66}\b`)},
	{"Slack Bot Token", regexp.MustCompile(`xoxb-[0-9]{10,13}-[0-9]{10,13}[a-zA-Z0-9-]*`)},
	{"Slack User Token", regexp.MustCompile(`xox[pe](?:-[0-9]{10,13}){3}-[a-zA-Z0-9-]{28,34}`)},
	{"Slack Webhook Url", regexp.MustCompile(`(?:https?://)?hooks\.slack\.com/(?:services|workflows|triggers)/[A-Za-z0-9+/]{43,56}`)},
	{"Stripe Access Token", regexp.MustCompile(`\b(?:sk|rk)_(?:test|live|prod)_[a-zA-Z0-9]{10,99}\b`)},
	{"Twilio API Key", regexp.MustCompile(`SK[0-9a-fA-F]{32}`)},
}

// Find names the kinds text holds, in Kinds' order.
func Find(text string) []string {
	var out []string
	for _, k := range Kinds {
		if k.re.MatchString(text) {
			out = append(out, k.Name)
		}
	}
	return out
}

// Limits of the report (the tool's description).
const (
	MaxFindings = 100
	MaxSkipped  = 30
)

// Finding is a file that may hold a secret.
type Finding struct {
	Path  string // relative, slash-separated
	Kinds []string
}

// Skip is a file or folder the scan did not read, and why.
type Skip struct {
	Path, Why string
}

// Report is a scan's outcome.
type Report struct {
	Folder   string
	Scanned  int
	Findings []Finding
	Skipped  []Skip
}

// Scan reads folder.
func Scan(folder string) (*Report, error) {
	st, err := os.Stat(folder)
	if err != nil || !st.IsDir() {
		return nil, fmt.Errorf("the scan could not read %s", folder)
	}
	r := &Report{Folder: folder}
	err = filepath.WalkDir(folder, func(p string, d fs.DirEntry, err error) error {
		rel, _ := filepath.Rel(folder, p)
		rel = filepath.ToSlash(rel)
		if err != nil {
			if p != folder {
				r.Skipped = append(r.Skipped, Skip{rel, "could not be read"})
			}
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if p == folder {
			return nil
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			r.Skipped = append(r.Skipped, Skip{rel, "a link, which the scan does not follow"})
			return nil
		}
		if !d.Type().IsRegular() {
			r.Skipped = append(r.Skipped, Skip{rel, "not a regular file"})
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			r.Skipped = append(r.Skipped, Skip{rel, "could not be read"})
			return nil
		}
		r.Scanned++
		kinds := Find(string(b))
		for _, k := range Find(d.Name()) {
			if !contains(kinds, k) {
				kinds = append(kinds, k)
			}
		}
		if len(kinds) > 0 {
			r.Findings = append(r.Findings, Finding{rel, kinds})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("the scan could not read %s", folder)
	}
	sort.Slice(r.Findings, func(i, j int) bool { return r.Findings[i].Path < r.Findings[j].Path })
	sort.Slice(r.Skipped, func(i, j int) bool { return r.Skipped[i].Path < r.Skipped[j].Path })
	return r, nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// shown is a path as the report names it: a path whose name holds a
// secret is "<name holding a secret>".
func shown(p string) string {
	if len(Find(p)) > 0 {
		return "<name holding a secret>"
	}
	return p
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// Text is the tool's answer, opened and closed by its Result: line.
func (r *Report) Text() string {
	var head string
	switch {
	case len(r.Findings) > 0:
		head = "Result: possible secrets in " + plural(len(r.Findings), "file", "files")
	default:
		head = "Result: no known key or token format found"
	}
	if n := len(r.Skipped); n > 0 {
		head += "; " + plural(n, "file or folder was", "files or folders were") + " not scanned"
	}
	if len(r.Findings) > 0 {
		head += ". Values are not shown."
	} else {
		head += "."
	}
	lines := []string{head, fmt.Sprintf("Scanned %s in %s for known key and token formats.", plural(r.Scanned, "file", "files"), r.Folder)}
	for i, f := range r.Findings {
		if i == MaxFindings {
			lines = append(lines, fmt.Sprintf("… and %d more", len(r.Findings)-MaxFindings))
			break
		}
		lines = append(lines, "✘ "+shown(f.Path)+": "+strings.Join(f.Kinds, ", "))
	}
	for i, s := range r.Skipped {
		if i == MaxSkipped {
			lines = append(lines, fmt.Sprintf("… and %d more not scanned", len(r.Skipped)-MaxSkipped))
			break
		}
		lines = append(lines, "⚠ "+shown(s.Path)+": not scanned ("+s.Why+")")
	}
	lines = append(lines, head)
	return strings.Join(lines, "\n")
}

// Refused is the answer when the scan could not run.
func Refused(why string) string {
	return "Result: the scan could not run: " + why + "."
}
