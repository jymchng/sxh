package transcript

import (
	"regexp"
	"strconv"
	"strings"
)

// Git operations of a shell command (REND-24). Claude Code 2.1.337
// reads each Bash command of a group together with its output (bundle:
// tan, called from the group accumulator's tt) and names what it did in
// the group's label instead of counting it as a shell command:
//
//	Committed a1b2c3d, pushed to main, ran 1 shell command
//	Merged feature, created PR #12
//
// A command counts as a git operation when it committed, pushed, merged
// or rebased a branch, or acted on a pull request, and its output shows
// that it happened.

// gitCommit is a commit a command made.
type gitCommit struct {
	sha  string
	kind string // committed, amended, cherry-picked
}

// gitBranch is a branch a command merged or rebased onto.
type gitBranch struct {
	ref    string
	action string // merged, rebased
}

// gitPR is a pull (or merge) request a command acted on.
type gitPR struct {
	number int
	url    string
	action string
}

// gitOps is what one command did.
type gitOps struct {
	commit *gitCommit
	push   string // the branch pushed to ("" = none)
	branch *gitBranch
	pr     *gitPR
}

func (o gitOps) any() bool { return o.commit != nil || o.push != "" || o.branch != nil || o.pr != nil }

// gitSub matches `git [-c k=v | -C dir | --opt=v]... <sub>` (Claude
// Code's ws()).
func gitSub(sub string) *regexp.Regexp {
	return regexp.MustCompile(`\bgit(?:\s+-[cC]\s+\S+|\s+--[^\s=]+=\S+)*\s+` + sub + `\b`)
}

var (
	gitCommitRe     = gitSub("commit")
	gitCherryPickRe = gitSub("cherry-pick")
	gitPushRe       = gitSub("push")
	gitMergeRe      = gitSub("merge")
	gitRebaseRe     = gitSub("rebase")
	gitAmendRe      = regexp.MustCompile(`--amend\b`)
	gitDryRunRe     = regexp.MustCompile(`(?:^|\s)(?:-n|--dry-run)(?:\s|$)`)
	// `[main a1b2c3d] subject`, `[detached HEAD a1b2c3d]`, `[main (root-commit) a1b2c3d]`.
	gitCommitOutRe = regexp.MustCompile(`(?m)^\[(?:([\w./-]+)|detached HEAD)(?: \(root-commit\))? ([0-9a-f]{4,})\]`)
	// ` * [new branch]      main -> main`, `   a1b2c3d..d4e5f6a  main -> main`.
	gitPushLineRe  = regexp.MustCompile(`^[ \t]*(?:[+\-*!=]\s*)?(?:\[new branch\]|[0-9a-f]+\.\.+[0-9a-f]+)\s+(\S+)\s*->\s*(\S+)`)
	gitMergedOutRe = regexp.MustCompile(`Fast-forward|Merge made by`)
	gitEraseRe     = regexp.MustCompile(`\x1b\[[0-9;]*K`)
	gitColumnRe    = regexp.MustCompile(`\x1b\[[0-9]*G`)
	// Options of merge and rebase that take a value (Claude Code's g5).
	gitValueFlagRe = regexp.MustCompile(`^(?:-[efinqv]*[CFsxX]|--(?:cleanup|empty|exec|file|into-name|message|strategy|strategy-option|trailer|whitespace))$`)
	gitMergeMsgRe  = regexp.MustCompile(`^-[envq]*m$`)
	gitBadWordRe   = regexp.MustCompile("^(?:[\\d*]*[<>]|#)|[(`]|\\\\$|''.")
	gitRefRe       = regexp.MustCompile(`^[^"'$<>*?\\]+$`)

	ghWordRe     = regexp.MustCompile(`\b(?:gh|glab)\b`)
	prURLRe      = regexp.MustCompile(`https?://[^/\s"]+/([^\s"]+?)/(?:pull|pull-requests|-/merge_requests)/(\d+)`)
	prPathRe     = regexp.MustCompile(`/(?:pull|pull-requests|-/merge_requests)/\d+`)
	prTextRe     = regexp.MustCompile(`[Pp]ull request (?:(\S+)#)?#?(\d{1,9})\b`)
	prFailedRe   = regexp.MustCompile(`\bX Pull request `)
	prSplitRe    = regexp.MustCompile(`[\s"]+`)
	mrURLRe      = regexp.MustCompile(`/-/merge_requests/\d`)
	ghAPIErrorRe = regexp.MustCompile(`(?m)(?:^|\})gh: |"documentation_url"`)
)

// prActions are Claude Code's Zi (gh) and ic (glab) tables.
var ghPRActions = []struct {
	re     *regexp.Regexp
	action string
}{
	{regexp.MustCompile(`\bgh\s+pr\s+create\b`), "created"},
	{regexp.MustCompile(`\bgh\s+pr\s+edit\b`), "edited"},
	{regexp.MustCompile(`\bgh\s+pr\s+merge\b`), "merged"},
	{regexp.MustCompile(`\bgh\s+pr\s+comment\b`), "commented"},
	{regexp.MustCompile(`\bgh\s+pr\s+close\b`), "closed"},
	{regexp.MustCompile(`\bgh\s+pr\s+reopen\b`), "reopened"},
	{regexp.MustCompile(`\bgh\s+pr\s+ready\b`), "ready"},
}

var glabMRActions = []struct {
	re     *regexp.Regexp
	action string
}{
	{regexp.MustCompile(`\bglab\s+mr\s+create\b`), "created"},
	{regexp.MustCompile(`\bglab\s+mr\s+update\b`), "edited"},
	{regexp.MustCompile(`\bglab\s+mr\s+merge\b`), "merged"},
	{regexp.MustCompile(`\bglab\s+mr\s+note\b`), "commented"},
	{regexp.MustCompile(`\bglab\s+mr\s+close\b`), "closed"},
	{regexp.MustCompile(`\bglab\s+mr\s+reopen\b`), "reopened"},
}

// prVerbs is the label verb of each action (Claude Code's X4).
var prVerbs = map[string]string{
	"created": "created", "edited": "edited", "merged": "merged", "commented": "commented on",
	"closed": "closed", "reopened": "reopened", "ready": "marked ready", "draft": "marked draft",
	"auto-merge-enabled": "enabled auto-merge on", "auto-merge-disabled": "disabled auto-merge on",
}

// prAlready is the state gh reports when the action changed nothing
// (`! Pull request o/r#12 was already merged`; Claude Code's m5).
var prAlready = map[string]string{
	"merged": "merged|queued to merge", "closed": "closed|merged", "reopened": "open|merged",
	"ready": `"ready for review"`, "draft": `"in draft"`,
	"auto-merge-enabled": "merged|queued to merge", "auto-merge-disabled": "merged|queued to merge",
}

// replaceQuoted replaces every quoted string of a shell command with
// fn(its length, quotes included) (Claude Code's Ar). An unclosed quote
// stays as it is.
func replaceQuoted(s string, fn func(n int) string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		if c != '\'' && c != '"' {
			b.WriteByte(c)
			i++
			continue
		}
		end := -1
		if c == '\'' {
			if j := strings.IndexByte(s[i+1:], '\''); j >= 0 {
				end = i + 1 + j
			}
		} else {
			for j := i + 1; j < len(s); j++ {
				if s[j] == '\\' {
					j++
					continue
				}
				if s[j] == '"' {
					end = j
					break
				}
			}
		}
		if end < 0 {
			b.WriteByte(c)
			i++
			continue
		}
		b.WriteString(fn(end + 1 - i))
		i = end + 1
	}
	return b.String()
}

// cleanGitOutput is Claude Code's iy: erase-line sequences go, column
// moves and carriage returns start a line.
func cleanGitOutput(s string) string {
	s = gitEraseRe.ReplaceAllString(s, "")
	s = gitColumnRe.ReplaceAllString(s, "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

// firstSegment is the text up to the first shell separator.
func firstSegment(s string, seps string) string {
	if i := strings.IndexAny(s, seps); i >= 0 {
		return s[:i]
	}
	return s
}

// matchMerge finds `git merge` that is not `git merge-base` and the
// like (Claude Code's vO has the lookahead `(?!-)`).
func matchMerge(cmd string) (end int, ok bool) {
	for _, loc := range gitMergeRe.FindAllStringIndex(cmd, -1) {
		if loc[1] >= len(cmd) || cmd[loc[1]] != '-' {
			return loc[1], true
		}
	}
	return 0, false
}

// pushedBranch is the remote branch a push's output names: the lines
// under `To <remote>`, else any `a -> b` line that is not a fetch
// (`main -> origin/main`).
func pushedBranch(out string) string {
	lines := strings.Split(cleanGitOutput(out), "\n")
	var kept []string
	for _, l := range lines {
		if l != "" {
			kept = append(kept, l)
		}
	}
	for i, l := range kept {
		if !strings.HasPrefix(l, "To ") {
			continue
		}
		for _, n := range kept[i+1:] {
			if n[0] != ' ' && n[0] != '\t' {
				break
			}
			if m := gitPushLineRe.FindStringSubmatch(n); m != nil {
				return m[2]
			}
		}
	}
	for _, l := range strings.Split(out, "\n") {
		if m := gitPushLineRe.FindStringSubmatch(strings.TrimRight(l, "\r")); m != nil && !strings.HasSuffix(m[2], "/"+m[1]) {
			return m[2]
		}
	}
	return ""
}

// branchRef is the ref a `git merge` or `git rebase` names: the first
// word after the subcommand that is not an option or an option's value
// (Claude Code's y5). "" when it cannot be told.
func branchRef(cmd, action string) string {
	find := func(s string) (int, bool) {
		if action == "merged" {
			return matchMerge(s)
		}
		if loc := gitRebaseRe.FindStringIndex(s); loc != nil {
			return loc[1], true
		}
		return 0, false
	}
	empty := func(int) string { return "''" }
	g := replaceQuoted(cmd, empty)
	end, ok := find(g)
	if !ok {
		g = cmd
		if end, ok = find(g); !ok {
			return ""
		}
	}
	rest := replaceQuoted(g[end:], empty)
	rest = strings.NewReplacer("\\\r\n", " ", "\\\n", " ", "`\r\n", " ", "`\n", " ").Replace(rest)
	rest = strings.TrimSpace(firstSegment(rest, "&|;)\n"))
	value := false
	for _, w := range strings.Fields(rest) {
		if gitBadWordRe.MatchString(w) {
			return ""
		}
		if !value && !strings.HasPrefix(w, "-") {
			if gitRefRe.MatchString(w) {
				return w
			}
			return ""
		}
		value = !value && (gitValueFlagRe.MatchString(w) || (action == "merged" && gitMergeMsgRe.MatchString(w)))
	}
	return ""
}

// prAction is what a gh or glab command does to a pull request ("" =
// nothing; Claude Code's qy). gh reports whether the command is gh's.
func prAction(cmd string) (action string, gh bool) {
	if !ghWordRe.MatchString(cmd) {
		return "", false
	}
	blank := replaceQuoted(cmd, func(int) string { return " " })
	for _, a := range ghPRActions {
		if !a.re.MatchString(cmd) {
			continue
		}
		switch {
		case a.action == "merged" && regexp.MustCompile(`--disable-auto\b`).MatchString(blank):
			return "auto-merge-disabled", true
		case a.action == "merged" && regexp.MustCompile(`--auto\b`).MatchString(blank):
			return "auto-merge-enabled", true
		case a.action == "ready" && regexp.MustCompile(`--undo\b`).MatchString(blank):
			return "draft", true
		}
		return a.action, true
	}
	for _, a := range glabMRActions {
		if !a.re.MatchString(cmd) {
			continue
		}
		if a.action == "edited" {
			switch {
			case regexp.MustCompile(`--ready\b`).MatchString(blank):
				return "ready", false
			case regexp.MustCompile(`--draft\b`).MatchString(blank):
				return "draft", false
			}
		}
		return a.action, false
	}
	return "", false
}

// lastPRURL is the last pull or merge request URL in a text (Claude
// Code's Yu): its number and the URL.
func lastPRURL(out string) (int, string, bool) {
	if !prPathRe.MatchString(out) {
		return 0, "", false
	}
	var last []string
	for _, tok := range prSplitRe.Split(out, -1) {
		locs := prPathRe.FindAllStringIndex(tok, -1)
		if len(locs) == 0 {
			continue
		}
		if ms := prURLRe.FindAllStringSubmatch(tok[:locs[len(locs)-1][1]], -1); len(ms) > 0 {
			last = ms[len(ms)-1]
		}
	}
	if last == nil || len(last[2]) > 9 || len(last[0]) > 2048 {
		return 0, "", false
	}
	n, err := strconv.Atoi(last[2])
	if err != nil {
		return 0, "", false
	}
	return n, last[0], true
}

// ghAPIPR is a pull request created or merged through `gh api` (Claude
// Code's f5 and HO, without its shell parser: the command must hold one
// gh call).
func ghAPIPR(cmd, out string) *gitPR {
	if strings.Count(cmd, "gh ")+strings.Count(cmd, "gh\t") != 1 || !regexp.MustCompile(`\bgh\s+api\b`).MatchString(cmd) || ghAPIErrorRe.MatchString(out) {
		return nil
	}
	raw := strings.Fields(strings.NewReplacer(`"`, "", `'`, "").Replace(cmd))
	method, hasField := "", false
	for i, w := range raw {
		switch {
		case w == "-X" || w == "--method":
			if i+1 < len(raw) {
				method = strings.ToUpper(raw[i+1])
			}
		case strings.HasPrefix(w, "--method="):
			method = strings.ToUpper(strings.TrimPrefix(w, "--method="))
		case strings.HasPrefix(w, "-X") && len(w) > 2:
			method = strings.ToUpper(strings.TrimPrefix(strings.TrimPrefix(w, "-X"), "="))
		case w == "-f" || w == "-F" || w == "--field" || w == "--raw-field" || w == "--input" ||
			strings.HasPrefix(w, "--field=") || strings.HasPrefix(w, "--raw-field=") || strings.HasPrefix(w, "--input="):
			hasField = true
		}
	}
	if method == "" {
		method = "GET"
		if hasField {
			method = "POST"
		}
	}
	pulls := regexp.MustCompile(`^/?repos/(?:[^/]+/[^/]+|\$[^/]+)/pulls$`)
	merge := regexp.MustCompile(`^/?repos/(?:[^/]+/[^/]+|\$[^/]+)/pulls/(\d{1,9})/merge$`)
	for _, w := range raw {
		switch {
		case method == "PUT" && merge.MatchString(w):
			if strings.Contains(out, "Pull Request successfully merged") || regexp.MustCompile(`(?im)\bmerged"?: ?true\b|^true\r?$`).MatchString(out) {
				n, _ := strconv.Atoi(merge.FindStringSubmatch(w)[1])
				return &gitPR{number: n, action: "merged"}
			}
		case method == "POST" && pulls.MatchString(w):
			var urls []string
			for _, m := range regexp.MustCompile(`(?m)"html_url": ?"([^"\s]+)"|^(http\S+)\r?$`).FindAllStringSubmatch(out, -1) {
				urls = append(urls, m[1]+m[2])
			}
			seen := map[string]bool{}
			var n int
			var u string
			for _, x := range urls {
				if num, url, ok := lastPRURL(x); ok && !seen[url] {
					seen[url], n, u = true, num, url
				}
			}
			if len(seen) == 1 {
				return &gitPR{number: n, url: u, action: "created"}
			}
		}
	}
	return nil
}

// parseGitOps reads what a shell command did from its text and its
// output (Claude Code's tan).
func parseGitOps(cmd, out string) gitOps {
	var ops gitOps
	cherry := gitCherryPickRe.MatchString(cmd)
	if gitCommitRe.MatchString(cmd) || cherry {
		if m := gitCommitOutRe.FindStringSubmatch(cleanGitOutput(out)); m != nil {
			kind := "committed"
			switch {
			case cherry:
				kind = "cherry-picked"
			case gitAmendRe.MatchString(cmd):
				kind = "amended"
			}
			ops.commit = &gitCommit{sha: m[2], kind: kind}
		}
	}
	if loc := gitPushRe.FindStringIndex(cmd); loc != nil {
		if !gitDryRunRe.MatchString(firstSegment(cmd[loc[1]:], "&|;\n")) {
			ops.push = pushedBranch(out)
		}
	}
	if _, ok := matchMerge(cmd); ok && gitMergedOutRe.MatchString(out) {
		if ref := branchRef(cmd, "merged"); ref != "" {
			ops.branch = &gitBranch{ref: ref, action: "merged"}
		}
	}
	if gitRebaseRe.MatchString(cmd) && strings.Contains(out, "Successfully rebased") {
		if ref := branchRef(cmd, "rebased"); ref != "" {
			ops.branch = &gitBranch{ref: ref, action: "rebased"}
		}
	}
	if action, gh := prAction(cmd); action != "" {
		failed := action != "created" && action != "edited" && action != "commented" && prFailedRe.MatchString(out)
		if !failed {
			if n, u, ok := lastPRURL(out); ok {
				ops.pr = &gitPR{number: n, url: u, action: action}
			} else if gh {
				if m := prTextRe.FindStringSubmatch(out); m != nil {
					n, _ := strconv.Atoi(m[2])
					ops.pr = &gitPR{number: n, action: action}
				}
			}
			if ops.pr != nil {
				if st, ok := prAlready[action]; ok {
					re := regexp.MustCompile(`(?m)! Pull request [^\s#]*#` + strconv.Itoa(ops.pr.number) + `\b.{0,300} (?:is|was) already (?:` + st + `)$`)
					if re.MatchString(out) {
						ops.pr = nil // nothing changed
					}
				}
				return ops
			}
		}
	}
	if ops.pr == nil {
		ops.pr = ghAPIPR(cmd, out)
	}
	return ops
}

// prLabel is `PR #12`, or `MR !12` for a GitLab merge request.
func (p gitPR) label() string {
	if p.url != "" && mrURLRe.MatchString(p.url) {
		return "MR !" + strconv.Itoa(p.number)
	}
	return "PR #" + strconv.Itoa(p.number)
}
