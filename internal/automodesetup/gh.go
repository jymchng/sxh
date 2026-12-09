package automodesetup

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
)

const (
	titleVisibility = "Repo visibility & branch protection (via gh)"
	titleSiblings   = "Sibling repo docs (via gh — unverified provenance)"

	notQueryable    = "not queryable here"
	inferVisibility = "Infer visibility from the remote hostname in Repo facts, or ask."
)

var (
	repoNameRE    = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9_.-]*$`)
	displayNameRE = regexp.MustCompile(`^[\w.][\w ./-]{0,119}$`)
)

func safeRepoName(s string) bool { return s != "." && s != ".." && repoNameRE.MatchString(s) }

// ghEnv pins gh to github.com and keeps enterprise tokens (and, when
// GH_HOST pointed elsewhere, every token) out of the call.
func ghEnv() []string {
	other := false
	if h, ok := os.LookupEnv("GH_HOST"); ok && !isGitHub(h) {
		other = true
	}
	var env []string
	for _, kv := range os.Environ() {
		name := kv
		if i := strings.IndexByte(kv, '='); i >= 0 {
			name = kv[:i]
		}
		switch name {
		case "GH_HOST", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN":
			continue
		case "GH_TOKEN", "GITHUB_TOKEN":
			if other {
				continue
			}
		}
		env = append(env, kv)
	}
	return append(env, "GH_HOST=github.com", "GH_PROMPT_DISABLED=1")
}

func (g *gatherer) gh(ctx context.Context, args ...string) runResult {
	ctx, cancel := context.WithTimeout(ctx, stepBudget)
	defer cancel()
	out, errOut, code := g.d.Run(ctx, "", ghEnv(), "gh", args...)
	return runResult{out, errOut, code}
}

// capabilityMiss is a gh failure that only means "cannot ask here": gh
// missing, not signed in, or the repository not visible to the token.
func capabilityMiss(r runResult) bool {
	return r.code == 127 || r.code == 4 || r.code == 1 && r.stderr == ""
}

func visibilityBlock(body string) string {
	return "### " + titleVisibility + "\n\n" + strings.TrimSpace(body) + "\n"
}

func visibilityWord(v any) string {
	s, _ := v.(string)
	switch s = strings.ToLower(s); s {
	case "public", "private", "internal":
		return s
	}
	return ""
}

func codeList(names []string, limit int) string {
	more := ""
	if len(names) > limit {
		more = " (+" + itoa(len(names)-limit) + " more)"
		names = names[:limit]
	}
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = "`" + n + "`"
	}
	return strings.Join(q, ", ") + more
}

func renderVisibility(r runResult) string {
	if r.code != 0 {
		return notQueryable
	}
	var doc map[string]any
	text := r.stdout
	if text == "" {
		text = "{}"
	}
	if json.Unmarshal([]byte(text), &doc) != nil {
		return notQueryable
	}
	if v := visibilityWord(doc["visibility"]); v != "" {
		return v
	}
	return notQueryable
}

func renderRulesets(r runResult) string {
	if r.code != 0 {
		return notQueryable
	}
	text := r.stdout
	if text == "" {
		text = "[]"
	}
	var list []map[string]any
	if json.Unmarshal([]byte(text), &list) != nil {
		return notQueryable
	}
	total := len(list)
	if total == 0 {
		return "none listed"
	}
	var shown []string
	hidden := 0
	for _, it := range list {
		name, ok1 := it["name"].(string)
		enf, ok2 := it["enforcement"].(string)
		enf = strings.ToLower(enf)
		if ok1 && ok2 && (enf == "active" || enf == "evaluate" || enf == "disabled") && displayNameRE.MatchString(name) {
			shown = append(shown, "`"+name+"` - "+enf)
		} else {
			hidden++
		}
	}
	firstPage := ""
	if total == 100 {
		firstPage = " (first 100 only — more may exist)"
	}
	if len(shown) == 0 {
		return itoa(total) + " listed, all names outside the display charset, redacted" + firstPage
	}
	more := ""
	if len(shown) > 20 {
		more = " (+" + itoa(len(shown)-20) + " more)"
		shown = shown[:20]
	}
	redacted := ""
	if hidden > 0 {
		redacted = " (+" + itoa(hidden) + " names outside the display charset, redacted)"
	}
	return strings.Join(shown, ", ") + more + redacted + firstPage
}

func renderBranches(r runResult) string {
	if r.code != 0 {
		return notQueryable
	}
	var names, shown []string
	for _, l := range strings.Split(r.stdout, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			names = append(names, l)
			if displayNameRE.MatchString(l) {
				shown = append(shown, l)
			}
		}
	}
	if len(names) == 0 {
		return "none listed"
	}
	firstPage := ""
	if len(names) == 100 {
		firstPage = " (first 100 only — more may exist)"
	}
	if len(shown) == 0 {
		return itoa(len(names)) + " listed, all names outside the display charset, redacted" + firstPage
	}
	redacted := ""
	if n := len(names) - len(shown); n > 0 {
		redacted = " (+" + itoa(n) + " names outside the display charset, redacted)"
	}
	return codeList(shown, 20) + redacted + firstPage
}

func renderOrgSplit(r runResult) string {
	if r.code != 0 {
		return "_" + notQueryable + " (gh unavailable, unauthenticated, or token lacks org scope)._"
	}
	text := r.stdout
	if text == "" {
		text = "[]"
	}
	var list []map[string]any
	if json.Unmarshal([]byte(text), &list) != nil {
		return "_" + notQueryable + " (gh output unparseable)._"
	}
	type repo struct{ name, visibility, pushed string }
	var repos []repo
	hidden := 0
	for _, it := range list {
		name, ok := it["name"].(string)
		_, visOK := it["visibility"].(string)
		pushed, pushedOK := it["pushedAt"].(string)
		if !ok || !visOK || !(pushedOK || it["pushedAt"] == nil) {
			hidden++
			continue
		}
		vis := visibilityWord(it["visibility"])
		if !safeRepoName(name) || len(name) > 100 || vis == "" {
			hidden++
			continue
		}
		repos = append(repos, repo{name, vis, pushed})
	}
	sort.SliceStable(repos, func(i, j int) bool { return repos[i].pushed > repos[j].pushed })
	if len(repos) > 50 {
		repos = repos[:50]
	}
	groups := map[string][]string{}
	for _, r := range repos {
		groups[r.visibility] = append(groups[r.visibility], r.name)
	}
	note := ""
	if hidden > 0 {
		note = "(+" + itoa(hidden) + " outside the display charset or visibility enum, redacted)"
	}
	if len(groups) == 0 {
		if hidden > 0 {
			return "_none listed " + note + "_"
		}
		return "_none listed_"
	}
	var kinds []string
	for k := range groups {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	lines := make([]string, len(kinds))
	for i, k := range kinds {
		lines[i] = "- " + k + ": " + codeList(groups[k], 20)
	}
	out := strings.Join(lines, "\n")
	if hidden > 0 {
		out += "\n_" + note + "_"
	}
	return out
}

// originRepo is host, owner and name of the origin remote when it has
// the plain owner/repo shape on a known host.
func (g *gatherer) originRepo(ctx context.Context, extraHost string) (host, owner, name string) {
	origin := g.git(ctx, "remote", "get-url", "origin")
	if origin == "" {
		return
	}
	parts := strings.Split(HostOwnerRepo(origin, extraHost), "/")
	if len(parts) != 3 {
		return
	}
	return parts[0], parts[1], parts[2]
}

func (g *gatherer) visibilitySection(ctx context.Context, allProjects bool) string {
	if g.d.NoExternalCalls {
		return visibilityBlock("_Not queryable here (nonessential traffic disabled, policy-restricted, or the organization's policy not loaded). " + inferVisibility + "_")
	}
	host, owner, name := g.originRepo(ctx, "")
	if host == "" {
		return visibilityBlock("_Not queryable here (org/repo not derivable from origin remote — missing, an unsupported or GHE host, or not a plain owner/repo URL shape). " + inferVisibility + "_")
	}
	if host != "github.com" {
		return visibilityBlock("_Not queryable here (origin remote is not github.com — GHE/other hosts not yet supported). " + inferVisibility + "_")
	}
	full := owner + "/" + name
	var view, rules, branches runResult
	list := runResult{code: -1}
	var wg sync.WaitGroup
	call := func(dst *runResult, args ...string) {
		wg.Add(1)
		go func() { defer wg.Done(); *dst = g.gh(ctx, args...) }()
	}
	call(&view, "repo", "view", full, "--json", "visibility")
	call(&rules, "api", "repos/"+full+"/rulesets?per_page=100", "--jq", "[.[] | {name, enforcement}]")
	call(&branches, "api", "repos/"+full+"/branches?protected=true&per_page=100", "--jq", ".[].name")
	if allProjects {
		call(&list, "repo", "list", owner, "--limit", "100", "--json", "name,visibility,pushedAt")
	}
	wg.Wait()
	split := `_NOT GATHERED — the user picked "just this project" (Q2), was not asked yet, or the policy gate is off. Do not fetch this yourself; infer the org posture from Repo facts and Q1 instead._`
	if allProjects {
		split = renderOrgSplit(list)
	}
	return visibilityBlock(strings.Join([]string{
		"Repo: " + full,
		"Visibility: " + renderVisibility(view),
		"Rulesets: " + renderRulesets(rules),
		"Protected branches: " + renderBranches(branches),
		"",
		"#### Org repo split (top 50 by pushedAt)",
		split,
	}, "\n"))
}

// siblingDocsSection reads the instruction file or README of the three
// most recently pushed other repositories of the organization. It runs
// only for the "all projects" scope.
func (g *gatherer) siblingDocsSection(ctx context.Context, allProjects bool) string {
	if !allProjects {
		return section(titleSiblings, `_NOT GATHERED — the user picked "just this project" (Q2), or was not asked before this ran. No sibling repos were fetched. Do not fetch them yourself._`)
	}
	extra := ""
	if origin := g.git(ctx, "remote", "get-url", "origin"); origin != "" {
		if h := remoteHost(RedactRemoteURL(origin)); h != "" && !isGitHub(h) {
			extra = h
		}
	}
	host, owner, name := g.originRepo(ctx, extra)
	if host == "" || !safeRepoName(owner) || !safeRepoName(name) {
		return section(titleSiblings, "_Org not derivable from origin remote (or unsafe token) — sibling docs not gathered._")
	}
	if g.d.NoExternalCalls {
		return section(titleSiblings, "_Not queryable here (nonessential traffic disabled, policy-restricted, or the organization's policy not loaded)._")
	}
	if !isGitHub(host) {
		return section(titleSiblings, "_Not queryable here (origin remote is not github.com — GHE/other hosts not yet supported)._")
	}
	const unavailable = "_Not queryable here (gh unavailable or unauthenticated)._"
	list := g.gh(ctx, "repo", "list", owner, "--limit", "5", "--json", "name,pushedAt")
	if list.code != 0 {
		return section(titleSiblings, unavailable)
	}
	text := list.stdout
	if text == "" {
		text = "[]"
	}
	var repos []map[string]any
	if json.Unmarshal([]byte(text), &repos) != nil {
		return section(titleSiblings, unavailable)
	}
	type repo struct{ name, pushed string }
	var rs []repo
	for _, it := range repos {
		n, ok := it["name"].(string)
		p, pok := it["pushedAt"].(string)
		if ok && (pok || it["pushedAt"] == nil) {
			rs = append(rs, repo{n, p})
		}
	}
	sort.SliceStable(rs, func(i, j int) bool { return rs[i].pushed > rs[j].pushed })
	var siblings []string
	for _, r := range rs {
		if !strings.EqualFold(r.name, name) && safeRepoName(r.name) && len(siblings) < 3 {
			siblings = append(siblings, r.name)
		}
	}
	blocks := make([]string, len(siblings))
	var wg sync.WaitGroup
	for i, sib := range siblings {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, doc := range []string{"CLAUDE.md", "AGENTS.md", "README.md"} {
				r := g.gh(ctx, "api", "repos/"+owner+"/"+sib+"/contents/"+doc, "--jq", ".content")
				if r.code != 0 || strings.TrimSpace(r.stdout) == "" {
					continue
				}
				raw, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(r.stdout), ""))
				if err != nil {
					continue
				}
				content, label := string(raw), doc
				if doc == "README.md" {
					content, label = cutChars(headLines(content, 40), readCap), doc+" (head)"
				} else {
					content = cutChars(content, docCap)
				}
				blocks[i] = quotedBlock("sibling "+owner+"/"+sib+"/"+label, content)
				return
			}
		}()
	}
	wg.Wait()
	var found []string
	for _, b := range blocks {
		if b != "" {
			found = append(found, b)
		}
	}
	if len(found) == 0 {
		return section(titleSiblings, "_No sibling docs found (org repos have no CLAUDE.md/README, or none listed)._")
	}
	return section(titleSiblings, strings.Join(found, "\n\n"))
}

func cutChars(s string, max int) string {
	if r := []rune(s); len(r) > max {
		return string(r[:max]) + "\n…[truncated at " + itoa(max) + " chars]"
	}
	return s
}
