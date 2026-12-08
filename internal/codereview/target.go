package codereview

import (
	"regexp"
	"strings"
)

// Review targets that are pull requests or merge requests (Claude Code
// vi, bi, afl, lLi, dLi): their diff comes from gh or glab.

// HostKind is the kind of a git host (Claude Code IA): "github",
// "gitlab", "bitbucket" or "other".
func HostKind(host string) string {
	h := strings.ToLower(host)
	if i := strings.LastIndexByte(h, ':'); i >= 0 {
		h = h[:i]
	}
	switch {
	case h == "github.com" || strings.HasSuffix(h, ".ghe.com"):
		return "github"
	case h == "gitlab.com":
		return "gitlab"
	case h == "bitbucket.org":
		return "bitbucket"
	}
	return "other"
}

const (
	reHost = `[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?)*`
	reSeg  = `[A-Za-z0-9_.][\w.-]*`
)

var (
	gitlabMRURL = regexp.MustCompile(`^(https?://` + reHost + `(?::\d{1,5})?/(?:` + reSeg + `/)+` + reSeg + `)/-/merge_requests/\d`)
	githubPRURL = regexp.MustCompile(`^https?://(` + reHost + `(?::\d{1,5})?)/(` + reSeg + `)/(` + reSeg + `)/pull/(\d{1,9})(?:[/?#]|$)`)
	mrIIDInURL  = regexp.MustCompile(`/-/merge_requests/(\d+)`)
	mrURLPath   = regexp.MustCompile(`/-/merge_requests/\d`)
	gitlabNum   = regexp.MustCompile(`^!?\d{1,6}$`)
	mrIIDDigits = regexp.MustCompile(`^\d{1,9}$`)
	bangNumber  = regexp.MustCompile(`^!(\d+)$`)
	safeRef     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)
	prNumber    = regexp.MustCompile(`^\d{1,6}$`)
)

// dotSegments reports a path segment "." or ".." (Claude Code's VZ
// refuses them).
func dotSegments(path string) bool {
	for _, s := range strings.Split(path, "/") {
		if s == "." || s == ".." {
			return true
		}
	}
	return false
}

// IsGitLabTarget is Claude Code afl: the target names a GitLab merge
// request, or the repository's remote is on GitLab.
func IsGitLabTarget(e, remoteHost string) bool {
	if mrURLPath.MatchString(e) || bangNumber.MatchString(e) {
		return true
	}
	if strings.HasPrefix(strings.ToLower(e), "http://") || strings.HasPrefix(strings.ToLower(e), "https://") {
		return false
	}
	return remoteHost != "" && HostKind(remoteHost) == "gitlab"
}

// gitlabIID is Claude Code lLi: the merge request number.
func gitlabIID(e string) string {
	o := ""
	if m := mrIIDInURL.FindStringSubmatch(e); m != nil {
		o = m[1]
	} else {
		o = bangNumber.ReplaceAllString(e, "$1")
	}
	if safeRef.MatchString(o) {
		return o
	}
	return ""
}

// gitlabProject is Claude Code dLi: the project URL of a merge request
// URL ("" otherwise).
func gitlabProject(e string) string {
	m := gitlabMRURL.FindStringSubmatch(e)
	if m == nil {
		return ""
	}
	if i := strings.Index(m[1], "://"); i >= 0 {
		rest := m[1][i+3:]
		if j := strings.IndexByte(rest, '/'); j >= 0 && dotSegments(rest[j+1:]) {
			return ""
		}
	}
	return m[1]
}

// prTarget is a pull or merge request whose diff a command prints.
type prTarget struct {
	name, noun, command, withoutPrDiff string
	byURL                              bool
}

func ghAPIDiff(repo, n string) string {
	return "gh api repos/" + repo + "/pulls/" + n + " -H 'Accept: application/vnd.github.diff'"
}

// targetOf is Claude Code vi.
func targetOf(e string, gitlab bool, remoteHost string) (prTarget, bool) {
	if gitlab {
		y, b := gitlabIID(e), gitlabProject(e)
		if b == "" {
			if !gitlabNum.MatchString(e) {
				return prTarget{}, false
			}
		} else if !mrIIDDigits.MatchString(y) {
			return prTarget{}, false
		}
		cmd := "glab mr diff " + y
		if b != "" {
			cmd += " -R " + b
		}
		return prTarget{name: "GitLab merge request " + y, noun: "merge request", command: cmd, byURL: b != ""}, true
	}
	if prNumber.MatchString(e) {
		if remoteHost != "" && HostKind(remoteHost) == "bitbucket" {
			return prTarget{}, false
		}
		return prTarget{name: "GitHub pull request " + e, noun: "pull request", command: "gh pr diff " + e,
			withoutPrDiff: ghAPIDiff("{owner}/{repo}", e)}, true
	}
	m := githubPRURL.FindStringSubmatch(e)
	if m == nil || m[2] == "." || m[2] == ".." || m[3] == "." || m[3] == ".." {
		return prTarget{}, false
	}
	host, owner, repo, n := m[1], m[2], m[3], m[4]
	g := "https://" + host + "/" + owner + "/" + repo + "/pull/" + n
	t := prTarget{name: "GitHub pull request " + g, noun: "pull request", byURL: true}
	if HostKind(host) == "github" {
		t.command = "gh pr diff " + n + " -R " + owner + "/" + repo
		t.withoutPrDiff = ghAPIDiff(owner+"/"+repo, n)
	} else {
		t.command = "gh pr diff " + g
	}
	return t, true
}

// section is Claude Code bi.
func (t prTarget) section(comment, fix, fork bool) string {
	w := "Could not read " + t.name + ": `" + t.command + "` was refused or failed"
	var y string
	switch {
	case fix || t.byURL:
		y = "If that leaves you without the diff, because a command was refused or failed, stop: post nothing, change no file, make no " + reportTool + " call, and reply with only this sentence, word for word, and no list of findings, not even an empty one: \"" + w + ", so nothing was reviewed.\""
	case comment:
		lead := "Then write this sentence, word for word, before the " + reportTool + " call"
		if fork {
			lead = "Then open your final reply with this sentence, word for word"
		}
		y = "If that leaves you without the diff, because a command was refused or failed, go on as if this section were not here: follow the instructions below, and post the findings as they say. " + lead + ": \"" + w + ", so this review and its comments are of the checked-out code.\""
	default:
		lead := "Then write these two sentences, word for word, before the " + reportTool + " call"
		if fork {
			lead = "Then open your final reply with these two sentences, word for word, above the findings, and keep the json fence where the output below shows one"
		}
		y = "If that leaves you without the diff, because a command was refused or failed, run the `git diff` commands below as if no target had been passed, and review the checked-out branch instead. " + lead + ": \"" + w + ". This review is of the checked-out branch instead, which may not be that " + t.noun + ".\"\n\nTwo cases end the review instead: the command answers that there is no such " + t.noun + ", or, falling back, you find that the checked-out branch has no diff. Then reply with only one sentence that says which, and no list of findings, not even an empty one, and make no " + reportTool + " call."
	}
	var b strings.Builder
	b.WriteString("That target is " + t.name + ", and its own diff is this review's scope. Get the diff with this command, run alone, with nothing chained, piped or redirected:\n\n```\n" + t.command + "\n```\n\nIt replaces every `git diff` command that the instructions below give for gathering the diff. This checkout may be on another branch")
	if t.byURL {
		b.WriteString(", or of another repository")
	}
	b.WriteString(", and must stay as it is: before you lean on a file here for context, check that it already has the diff's added lines, and where it does not, judge from the diff alone and report nothing from that file. If you start subagents, give each one the diff itself and this warning: they see none of this.")
	if fix {
		b.WriteString(" Apply a fix only to a file that already has the diff's added lines, and list every other finding as skipped.")
	}
	b.WriteString("\n")
	if t.withoutPrDiff != "" {
		b.WriteString("\nSome sessions have a gh with no `pr diff` command. Only if gh itself says so, run this in its place, alone too:\n\n```\n" + t.withoutPrDiff + "\n```\n")
	}
	b.WriteString("\n" + y + "\n\nUse the quoted words only where you could not read the diff. Where you did read it, leave them out altogether.\n\n")
	return b.String()
}
