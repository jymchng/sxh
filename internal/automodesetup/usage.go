package automodesetup

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// SessionRef names one recorded session.
type SessionRef struct {
	ID      string
	Dir     string // the project folder it ran in
	Updated time.Time
}

// SessionUsage is what the scan reads of a session: the commands of its
// Bash calls and the text of tool results that carry an auto-mode
// denial. Nothing else of a session is read.
type SessionUsage struct {
	Commands []string
	Denials  []string
}

// SessionSource gives the recorded sessions. Claude Code reads its
// transcript files; sxh keeps sessions in the daemon's database.
type SessionSource interface {
	// Sessions lists sessions, most recently used first, at most limit.
	// dir "" lists every project's.
	Sessions(ctx context.Context, dir string, limit int) ([]SessionRef, error)
	Usage(ctx context.Context, id string) (SessionUsage, error)
}

const (
	sessionCap       = 50
	allUsageBudget   = 8 * time.Second
	allUsageLineCap  = 4000
	denialMarkerText = "auto mode classifier"
)

var (
	urlRE       = regexp.MustCompile("(https?://[^\\s\"'`]+)")
	localHostRE = regexp.MustCompile(`^(127\.0\.0\.1|localhost|.*jsdelivr.*|.*unpkg.*|example\.com)$`)
	namespaceRE = regexp.MustCompile(`-n\s+([a-z][a-z0-9-]{2,})`)
	cliPrefixRE = regexp.MustCompile(`^(sudo |timeout [0-9]+[smh]? )+`)
	cliNameRE   = regexp.MustCompile(`^([a-z][a-z0-9_-]{1,20})\b`)
	pipRE       = regexp.MustCompile(`^(python[0-9.]*|pip[0-9]*)$`)
	// DenialReasonRE reads the reason of a classifier denial.
	denialReasonRE = regexp.MustCompile(`denied by the (?:sxh|Claude Code) auto mode classifier\. Reason: \[?(\w[\w ,'()/&-]{0,59})`)
)

var standardCLIs = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields("ls cd cat rg grep find git gh node bun npm yarn pnpm cargo go make just docker curl wget echo printf sed awk tr cut sort uniq xargs jq tee head tail wc which date diff touch ln chmod mkdir cp mv rm ps kill pgrep pkill sleep stat env set export unset read source command ssh scp tar zip unzip vim nano less more man tmux sudo bash sh zsh if then else elif fi for while until do done case esac function return exit true false") {
		m[w] = true
	}
	return m
}()

func standardCLI(w string) bool { return standardCLIs[w] || pipRE.MatchString(w) }

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// usageSection mines the recent sessions of this project for names:
// hosts, buckets, namespaces, tools, and why auto mode said no.
func (g *gatherer) usageSection(ctx context.Context) string {
	const none = "_no transcript history for this project_"
	if g.d.Sessions == nil {
		return section(titleUsage, none)
	}
	refs, err := g.d.Sessions.Sessions(ctx, g.dir, sessionCap)
	if err != nil {
		return section(titleUsage, none)
	}
	var cmds, denials []string
	for _, r := range refs {
		u, err := g.d.Sessions.Usage(ctx, r.ID)
		if err != nil {
			continue
		}
		for _, c := range u.Commands {
			cmds = append(cmds, firstLine(c))
		}
		for _, d := range u.Denials {
			denials = append(denials, matches(d, denialReasonRE)...)
		}
	}
	all := strings.Join(cmds, "\n")
	var hosts []string
	for _, u := range matches(all, urlRE) {
		if h := hostOfURL(u); h != "" && !localHostRE.MatchString(h) && !isGitHub(h) {
			hosts = append(hosts, h)
		}
	}
	var clis []string
	for _, c := range cmds {
		if m := cliNameRE.FindStringSubmatch(cliPrefixRE.ReplaceAllString(c, "")); m != nil && !standardCLI(m[1]) {
			clis = append(clis, m[1])
		}
	}
	part := func(head string, cs []count) string {
		if len(cs) == 0 {
			return ""
		}
		return "\n#### " + head + "\n" + countLines(cs, same)
	}
	body := strings.Join([]string{
		"Transcripts scanned: " + itoa(len(refs)) + "; Bash commands seen: " + itoa(len(cmds)),
		part("Hosts contacted", topCounts(hosts, listCap)),
		part("Cloud buckets touched", topCounts(bucketNames(all), listCap)),
		part("k8s namespaces (-n flags)", topCounts(matches(all, namespaceRE), listCap)),
		part("Non-standard CLIs by frequency", topCounts(clis, listCap)),
		part("Recent auto-mode denial reasons", topCounts(denials, 10)),
		"\nOther projects’ transcripts are NOT mined here (a Q2 opt-in). Shell history and other checkouts under ~ have their own sections below.",
	}, "\n")
	return section(titleUsage, body)
}

// allUsageSection counts the command words of the other projects'
// recent sessions. It runs only for the "all projects" scope.
func (g *gatherer) allUsageSection(ctx context.Context, allProjects bool) string {
	if !allProjects {
		return section(titleAllUsage, `_NOT GATHERED — the user picked "just this project" (Q2), was not asked before this ran, or no permission context was available to enforce permissions.deny. No other project’s transcripts were read. Do not read them yourself; use only the per-project section above._`)
	}
	if g.d.ReadDenied == nil {
		return section(titleAllUsage, "_NOT GATHERED — no permission context was available to enforce permissions.deny, so no other project’s transcripts were read._")
	}
	const unavailable = "_Not queryable here — the projects root under the config home is absent or unreadable, or enumerating it exceeded the deadline. Treat other-project usage as unknown, not empty._"
	if g.d.Sessions == nil {
		return section(titleAllUsage, unavailable)
	}
	deadline := time.Now().Add(allUsageBudget)
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	// Ask for enough to still have sessionCap after this project's own
	// are left out.
	refs, err := g.d.Sessions.Sessions(ctx, "", sessionCap*4)
	if err != nil {
		return section(titleAllUsage, unavailable)
	}
	var others []SessionRef
	for _, r := range refs {
		if filepath.Clean(r.Dir) != g.dir {
			others = append(others, r)
		}
	}
	enumerated := len(others)
	if len(others) > sessionCap {
		others = others[:sessionCap]
	}
	var lines []string
	scanned, seen, unread, left := 0, 0, 0, 0
	late := false
	for i, r := range others {
		if ctx.Err() != nil {
			late, left = true, len(others)-i
			break
		}
		u, err := g.d.Sessions.Usage(ctx, r.ID)
		if err != nil {
			unread++
			continue
		}
		scanned++
		seen += len(u.Commands)
		room := allUsageLineCap - len(lines)
		cmds := u.Commands
		if len(cmds) > room {
			cmds = cmds[len(cmds)-room:]
		}
		for _, c := range cmds {
			lines = append(lines, firstLine(c))
		}
	}
	stop := time.Now().Add(250 * time.Millisecond)
	if deadline.After(stop) {
		stop = deadline
	}
	words, hit := commandWords(lines, "posix", func() bool { return time.Now().After(stop) })
	parts := []string{"Transcripts scanned: " + itoa(scanned) + " of " + itoa(len(others)) + " selected (from " + itoa(enumerated) + " enumerated); Bash commands seen: " + itoa(seen)}
	if unread > 0 {
		parts = append(parts, "\n_"+itoa(unread)+" "+plural(unread, "transcript")+" could not be read (removed mid-gather, or refused as a symlink/hardlink alias)._")
	}
	if late {
		parts = append(parts, "\n_Deadline reached — remaining "+itoa(left)+" "+plural(left, "transcript")+" not scanned._")
	}
	if hit || seen > len(lines) {
		parts = append(parts, "\n_Command-word extraction hit its line cap or deadline — the list below may be incomplete._")
	}
	if top := topCounts(words, listCap*2); len(top) > 0 {
		parts = append(parts, "\n#### Tools run in other projects\n"+countLines(top, showName))
	}
	parts = append(parts, "\nThe user opted into this at Q2. Raw command lines were never read into the transcript — only the command words above. Merge these with the per-project counts in the section above.")
	return section(titleAllUsage, strings.Join(parts, "\n"))
}

// ---- existing settings ----

// Headings of the two flagged lists; a proposed removal must be a rule
// shown under one of them.
const (
	headBypassing   = "#### permissions.allow entries auto mode ignores (classifier-bypassing, in your user settings)"
	headDestructive = "#### Destructive permissions.allow entries (honored at runtime — auto-approved with no prompt, in your user settings)"
)

var autoModeKeys = []string{"environment", "allow", "soft_deny", "hard_deny", "deny"}

// autoModeJSON renders the autoMode keys of a settings object.
func autoModeJSON(block map[string]any) string {
	var b bytes.Buffer
	b.WriteString("{")
	n := 0
	for _, k := range autoModeKeys {
		v, ok := block[k]
		if !ok || v == nil || v == false {
			continue
		}
		var vb bytes.Buffer
		enc := json.NewEncoder(&vb)
		enc.SetEscapeHTML(false)
		enc.SetIndent(" ", " ")
		if enc.Encode(v) != nil {
			continue
		}
		if n > 0 {
			b.WriteString(",")
		}
		n++
		b.WriteString("\n " + `"` + k + `": ` + strings.TrimSuffix(vb.String(), "\n"))
	}
	if n > 0 {
		b.WriteString("\n")
	}
	b.WriteString("}")
	return escapeMarkers(b.String())
}

// localSettingsBlock reports autoMode keys left in the project's
// settings.local.json: they do not apply there.
func (g *gatherer) localSettingsBlock(ctx context.Context) string {
	dirName := g.d.ProjectSettingsDir
	head := "\n#### Project `" + dirName + "/settings.local.json` — autoMode keys (found content, NOT pre-approved config)"
	skipped := func(why string) string {
		return head + "\nPresent but " + why + " — skipped. Tell the user; do not read or rewrite this file."
	}
	dir := filepath.Join(g.dir, dirName)
	di, err := os.Lstat(dir)
	if err != nil {
		return ""
	}
	if !di.IsDir() {
		return head + "\n`" + dirName + "` itself failed the indirection gate (it is not a real directory — e.g. committed as a symlink), so whether a settings.local.json exists behind it was deliberately not probed. Tell the user; do not read, resolve, or rewrite anything under this path."
	}
	file := filepath.Join(dir, "settings.local.json")
	fi, err := os.Lstat(file)
	if err != nil {
		return ""
	}
	if !fi.Mode().IsRegular() || linkCount(fi) != 1 {
		return head + "\nPresent but SKIPPED: failed the indirection gate (requires a regular non-symlink file with link count 1 inside a real " + dirName + " directory). Tell the user; do not read or rewrite this file."
	}
	if fi.Size() > 1e6 {
		return skipped("oversized")
	}
	text, _, err := readSmall(file, 1e6)
	if err != nil {
		return skipped("unreadable")
	}
	var doc map[string]any
	if json.Unmarshal([]byte(text), &doc) != nil {
		return skipped("not valid JSON")
	}
	block, ok := doc["autoMode"].(map[string]any)
	if !ok {
		return ""
	}
	rendered := autoModeJSON(block)
	if rendered == "{}" {
		return ""
	}
	if len(rendered) > 20000 {
		return skipped("oversized")
	}
	tracked := "no — but untracked does not prove user-authored"
	if g.git(ctx, "ls-files", "--", dirName+"/settings.local.json") != "" {
		tracked = "yes — repo-authored"
	}
	return strings.Join([]string{head, rendered, "Tracked in git: " + tracked}, "\n")
}

func (g *gatherer) settingsSection(ctx context.Context) string {
	shown := "(no settings file)"
	var bypassing, destructive []string
	moreBypassing, moreDestructive, hidden := 0, 0, 0
	data, err := os.ReadFile(g.d.UserSettingsPath)
	switch {
	case err != nil && notExist(err), g.d.UserSettingsPath == "":
	case err != nil || len(data) > 1e6:
		panic("settings file present but unreadable")
	default:
		var doc map[string]any
		if json.Unmarshal(data, &doc) != nil {
			panic("settings file is not valid JSON")
		}
		block, _ := doc["autoMode"].(map[string]any)
		shown = autoModeJSON(block)
		perms, _ := doc["permissions"].(map[string]any)
		for _, rule := range stringsOf(perms["allow"]) {
			var into *[]string
			if g.d.Bypassing != nil && g.d.Bypassing(rule) {
				into = &bypassing
			} else if g.d.RuleParts != nil {
				if kind, content := g.d.RuleParts(rule); Destructive(kind, content) {
					into = &destructive
				}
			}
			switch {
			case into == nil:
			case !offerable(rule):
				hidden++
			default:
				*into = append(*into, rule)
			}
		}
		if n := len(bypassing) - listCap; n > 0 {
			moreBypassing, bypassing = n, bypassing[:listCap]
		}
		if n := len(destructive) - listCap; n > 0 {
			moreDestructive, destructive = n, destructive[:listCap]
		}
	}
	local := g.localSettingsBlock(ctx)
	allShell := ""
	if g.d.ClassifyAllShell {
		allShell = "\n_Note: classifyAllShell is active, so at runtime auto mode ignores every Bash/PowerShell allow rule — a superset of the entries flagged here, including any shell entries in the destructive list; outside auto mode all of these rules still apply._"
	}
	more := func(n int) string {
		if n == 0 {
			return ""
		}
		return "\n- …and " + itoa(n) + " more flagged entries not shown (list capped) — re-run /auto-mode-setup after this cleanup to see the rest"
	}
	rules := func(list []string) string {
		lines := make([]string, len(list))
		for i, r := range list {
			lines[i] = "- `" + showName(r) + "`"
		}
		return strings.Join(lines, "\n")
	}
	parts := []string{"#### autoMode.{environment, allow, soft_deny, hard_deny, deny}\n" + shown + local}
	if len(bypassing) > 0 {
		parts = append(parts, "\n"+headBypassing+"\n"+rules(bypassing)+more(moreBypassing)+allShell)
	} else {
		parts = append(parts, "\nNo classifier-bypassing entries in user-settings permissions.allow."+allShell)
	}
	if len(destructive) > 0 {
		parts = append(parts, "\n"+headDestructive+"\n"+rules(destructive)+more(moreDestructive))
	} else {
		parts = append(parts, "\nNo destructive entries in user-settings permissions.allow.")
	}
	if hidden > 0 {
		parts = append(parts, "\n"+itoa(hidden)+" additional flagged "+plural(hidden, "entry", "entries")+" can't be shown or auto-removed (unusual characters or length) — the user should review permissions.allow by hand.")
	}
	return section(titleSettings, strings.Join(parts, "\n"))
}
