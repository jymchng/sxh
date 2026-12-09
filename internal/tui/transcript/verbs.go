package transcript

import (
	"regexp"
	"strings"
	"unicode"
)

// The running form of a tool call's description ("Verify the build" →
// "Verifying the build"), as Claude Code 2.1.339 words a running group's
// row (its zqs/Kqs, chunk of q1r): the first word, when it is a verb the
// table knows, becomes its -ing form, and so does a known verb after
// "and", "then" or a comma ("Build and test it" → "Building and testing
// it"). Research: docs/cc-parity/research/working-line.md.

// verbPast and verbIng are Claude Code's irregular forms.
var verbPast = map[string]string{
	"begin": "began", "bind": "bound", "bring": "brought", "build": "built", "buy": "bought", "catch": "caught",
	"choose": "chose", "come": "came", "cut": "cut", "debug": "debugged", "dig": "dug", "do": "did", "draw": "drew",
	"feed": "fed", "feel": "felt", "fight": "fought", "find": "found", "fly": "flew", "forget": "forgot",
	"freeze": "froze", "get": "got", "give": "gave", "go": "went", "have": "had", "hide": "hid", "hit": "hit",
	"hold": "held", "input": "input", "keep": "kept", "know": "knew", "lead": "led", "leave": "left", "let": "let",
	"lose": "lost", "make": "made", "mean": "meant", "meet": "met", "override": "overrode", "overwrite": "overwrote",
	"pay": "paid", "put": "put", "quit": "quit", "read": "read", "rebuild": "rebuilt", "redo": "redid",
	"rerun": "reran", "reset": "reset", "rewrite": "rewrote", "run": "ran", "see": "saw", "seek": "sought",
	"send": "sent", "set": "set", "show": "showed", "shut": "shut", "sit": "sat", "sleep": "slept", "spend": "spent",
	"spin": "spun", "split": "split", "spread": "spread", "stand": "stood", "sweep": "swept", "sync": "synced",
	"take": "took", "teach": "taught", "tear": "tore", "tell": "told", "think": "thought", "throw": "threw",
	"understand": "understood", "undo": "undid", "unset": "unset", "win": "won", "unwrap": "unwrapped",
	"unzip": "unzipped", "write": "wrote",
}

var verbIng = map[string]string{
	"begin": "beginning", "commit": "committing", "control": "controlling", "debug": "debugging", "emit": "emitting",
	"equip": "equipping", "forget": "forgetting", "format": "formatting", "input": "inputting", "occur": "occurring",
	"omit": "omitting", "output": "outputting", "permit": "permitting", "prefer": "preferring", "quit": "quitting",
	"refer": "referring", "rerun": "rerunning", "reset": "resetting", "screenshot": "screenshotting",
	"snapshot": "snapshotting", "submit": "submitting", "sync": "syncing", "transfer": "transferring",
	"unset": "unsetting", "unwrap": "unwrapping", "unzip": "unzipping",
}

// notVerbs are the participles a first word must not be (Claude Code's m).
var notVerbs = func() map[string]bool {
	m := map[string]bool{}
	for k, v := range verbPast {
		if k != v {
			m[v] = true
		}
	}
	for _, w := range strings.Fields("been broken chosen done drawn driven eaten fallen forgotten given gone grown hidden known ridden risen seen shown spoken taken thrown torn worn written") {
		m[w] = true
	}
	return m
}()

// knownVerbs are the verbs a description may start with (Claude Code's b):
// the irregular ones but those that are also nouns, and a list.
var knownVerbs = func() map[string]bool {
	nouns := wordSet(strings.Fields("output input lead feed spread set cut split hit let put quit shut read go make dig tear win fly spin control permit have hold keep mean feel do see know think understand")...)
	m := map[string]bool{}
	for k := range verbPast {
		if !nouns[k] {
			m[k] = true
		}
	}
	for k := range verbIng {
		if !nouns[k] {
			m[k] = true
		}
	}
	for _, w := range strings.Fields(`add analyze append apply archive assert attempt autofix await benchmark bisect call capture check clone
collect compare compile compute confirm connect convert copy count create curl decode delete deploy detect discard dismiss display
download dump edit emit enable encode ensure enumerate evaluate execute expand expect export extract fetch fill filter fix flush focus
follow generate grep identify ignore import include inject insert inspect install invoke kill launch lint list load locate loop measure
merge monitor move navigate normalize parse patch pick ping pipe poll post prepare preview print probe profile prune publish pull push
queue rebase recheck record recover redirect reduce refresh regenerate reinstall relaunch reload remove rename render reopen repeat
replay reply report request resolve restart restore retry revert save scan screenshot scroll search select serialize serve settle skip
snapshot sort spawn squash stage start stash stop strip summarize switch sync tail tally test toggle touch trace track trigger trim
truncate try typecheck unblock uninstall unlink unmount unpack update upgrade upload validate verify visit wait walk warn wipe`) {
		m[w] = true
	}
	return m
}()

var (
	cvcEnd      = regexp.MustCompile(`(?i)[^aeiou][aeiou][bcdfghjklmnpqrstvz]$`)
	verbPrefix  = regexp.MustCompile(`(?i)^(re|un|de|pre|co|sub|over|out|mis|auto|post)-(.+)$`)
	thenNotVerb = regexp.MustCompile(`^(?:\s+\w+){0,2}\s+(?:is|are|was|were|has|have|do|does|did|will|would|should|can|could|passes|passed|fails|failed|exists|works|worked|succeeds|succeeded|stays|remains|looks|runs|ran|not|if|when|unless|whether)(?:n['’]t)?\b`)
	letters     = regexp.MustCompile(`^[A-Za-z]+$`)
)

func vowels(s string) int {
	n := 0
	for _, r := range strings.ToLower(s) {
		if strings.ContainsRune("aeiou", r) {
			n++
		}
	}
	return n
}

// ingForm is Claude Code's d: the -ing form of a verb.
func ingForm(e string) string {
	t := strings.ToLower(e)
	if v, ok := verbIng[t]; ok {
		return v
	}
	switch {
	case strings.HasSuffix(t, "ie"):
		return e[:len(e)-2] + "ying"
	case len(t) >= 2 && t[len(t)-1] == 'e' && !strings.ContainsRune("eoy", rune(t[len(t)-2])):
		return e[:len(e)-1] + "ing"
	case cvcEnd.MatchString(e) && vowels(e) == 1:
		return e + e[len(e)-1:] + "ing"
	case strings.HasSuffix(t, "c"):
		return e + "king"
	}
	return e + "ing"
}

// sameCase is Claude Code's h: t capitalised when e is.
func sameCase(e, t string) string {
	if e != "" && e[0] >= 'A' && e[0] <= 'Z' && t != "" {
		return strings.ToUpper(t[:1]) + t[1:]
	}
	return t
}

// isVerb is Claude Code's y: a word that can be a verb's base form.
func isVerb(e string) bool {
	if len(e) < 2 || len(e) > 16 || !letters.MatchString(e) || e == strings.ToUpper(e) {
		return false
	}
	t := strings.ToLower(e)
	if notVerbs[t] {
		return false
	}
	if _, ok := verbPast[t]; ok {
		return true
	}
	if strings.HasSuffix(t, "ing") && len(e) > 4 {
		return false
	}
	if strings.HasSuffix(t, "ed") && !strings.HasSuffix(t, "eed") && len(e) > 3 {
		return false
	}
	if strings.HasSuffix(t, "s") && !strings.HasSuffix(t, "ss") && !strings.HasSuffix(t, "us") && len(e) > 3 {
		return false
	}
	return strings.ContainsAny(t, "aeiouy")
}

// conjVerbs is Claude Code's l: a known verb after "and", "then" or a
// comma takes its -ing form too, unless the words after it make it a
// noun ("then the tests pass").
func conjVerbs(s string) string {
	var b strings.Builder
	i := 0
	for i < len(s) {
		start, glueEnd, ok := conjAt(s, i)
		if !ok {
			b.WriteByte(s[i])
			i++
			continue
		}
		// The verb: 2 to 16 lower-case letters, then the end, white
		// space, , ; ! ? or a full stop that ends the text or a word.
		j := glueEnd
		for j < len(s) && s[j] >= 'a' && s[j] <= 'z' {
			j++
		}
		w := s[glueEnd:j]
		end := j == len(s) || strings.ContainsRune(" \t\n,;!?", rune(s[j])) || (s[j] == '.' && (j+1 == len(s) || unicode.IsSpace(rune(s[j+1]))))
		if len(w) < 2 || len(w) > 16 || !end || !knownVerbs[w] || thenNotVerb.MatchString(s[j:]) {
			b.WriteString(s[start:glueEnd])
			i = glueEnd
			continue
		}
		b.WriteString(s[start:glueEnd] + ingForm(w))
		i = j
	}
	return b.String()
}

// conjAt matches the glue before a verb at s[i:]: "and "/"then " (one or
// more, not inside a word) or ", " (then any "and "/"then ").
func conjAt(s string, i int) (start, end int, ok bool) {
	word := func(at int) (int, bool) {
		for _, c := range []string{"and", "And", "then", "Then"} {
			if strings.HasPrefix(s[at:], c) {
				k := at + len(c)
				n := k
				for n < len(s) && unicode.IsSpace(rune(s[n])) {
					n++
				}
				if n > k {
					return n, true
				}
			}
		}
		return 0, false
	}
	if s[i] == ',' {
		k := i + 1
		for k < len(s) && unicode.IsSpace(rune(s[k])) {
			k++
		}
		if k == i+1 {
			return 0, 0, false
		}
		for {
			n, ok := word(k)
			if !ok || s[k] < 'a' || s[k] > 'z' {
				break
			}
			k = n
		}
		return i, k, true
	}
	if i > 0 {
		p := rune(s[i-1])
		if p == '-' || p == '_' || unicode.IsLetter(p) || unicode.IsDigit(p) {
			return 0, 0, false
		}
	}
	k, ok := word(i)
	if !ok {
		return 0, 0, false
	}
	for {
		n, ok := word(k)
		if !ok {
			break
		}
		k = n
	}
	return i, k, true
}

// runningForm is Claude Code's Kqs(…).running: the description with its
// leading verb (and the verbs after "and", "then", commas) in the -ing
// form, or "" when it does not start with a verb Claude Code knows.
func runningForm(desc string) string {
	t := strings.TrimLeft(desc, " \t\n")
	lead := desc[:len(desc)-len(t)]
	first, rest, _ := strings.Cut(t, " ")
	if i := strings.IndexAny(t, " \t\n"); i >= 0 {
		first, rest = t[:i], t[i:]
	} else {
		first, rest = t, ""
	}
	if first == "" {
		return ""
	}
	base := first
	if m := verbPrefix.FindStringSubmatch(first); m != nil {
		base = m[2]
	}
	low := strings.ToLower(base)
	_, past := verbPast[low]
	_, ing := verbIng[low]
	if !knownVerbs[low] && !past && !ing {
		return ""
	}
	if m := verbPrefix.FindStringSubmatch(first); m != nil && isVerb(m[2]) {
		p, c := m[1], m[2]
		if notVerbs[strings.ToLower(p+c)] || notVerbs[strings.ToLower(c)] {
			return ""
		}
		form := ingForm(c)
		if v, ok := verbIng[strings.ToLower(p+c)]; ok {
			form = v[len(p):]
		}
		return lead + p + "-" + sameCase(c, form) + conjVerbs(rest)
	}
	if !isVerb(first) {
		return ""
	}
	return lead + sameCase(first, ingForm(first)) + conjVerbs(rest)
}
