package jobstate

import (
	"regexp"
	"strings"
)

// Preclassify is Claude Code's cQr: the markers and closing shapes that
// decide a state without the model. nil means "ask the model". Go's
// regexp has no lookaround; where Claude Code's expressions use it the
// surrounding text is checked by hand (helpers below).

var (
	resultRE     = regexp.MustCompile(`(?i)(?:^|\n)\s*result:\s*(.+?)\s*(?:\n|$)`)
	nextRE       = regexp.MustCompile(`(?i)(?:^|\n)\s*next:\s*\S`)
	failedRE     = regexp.MustCompile(`(?i)(?:^|\n)\s*failed\s*[:—–-]\s*(.{3,200}?)(?:\n|$)`)
	needsInputRE = regexp.MustCompile(`(?i)(?:^|\n)\s*needs input\s*[:—–-]\s*(.{3,200}?)(?:\n|$)`)
	blockedRE    = regexp.MustCompile(`(?i)(?:^|\n)\s*blocked\s*[:—–-]\s*(.{3,200}?)(?:\n|$)`)
	imBlockedRE  = regexp.MustCompile(`(?i)\bI'?m blocked\s*[:—–-]\s*(.{3,200}?)(?:\n|$)`)
	paragraphRE  = regexp.MustCompile(`\n\s*\n`)
	nothingRE    = regexp.MustCompile(`(?i)\bnothing (?:needed|required) from you\b|\bno(?: user)? action (?:needed|required)\b`)
	trailingQRE  = regexp.MustCompile(`[?？]\s*$`)
	trailingQCut = regexp.MustCompile(`[?？\s]+$`)
	leadPunctRE  = regexp.MustCompile(`^[.!?\s]+`)
	waitExtRE    = regexp.MustCompile(`(?i)\b(?:waiting (?:for|on)|pending)\s+(?:the\s+)?(?:CI|build|tests?|reviewer|deploy(?:ment)?|workflow|checks?|rollout|merge queue)\b`)
	askVerbRE    = regexp.MustCompile(`(?i)\b(please (?:run|provide|confirm|clarify|choose|let me know)|let me know (?:which|what|how|when)|which (?:option|approach|one)|should I (?:proceed|continue|use))\b`)
	authProseRE  = regexp.MustCompile(`(?i)\b(not logged in|please run /login|authentication failed|invalid api key|oauth token (?:expired|revoked)|credit balance (?:is )?too low|usage limit reached|mcp (?:server )?(?:authentication|auth|authorization|unauthorized)|mcp (?:server )?(?:credential|token) (?:missing|expired|invalid)|401 unauthorized|403 forbidden|token (?:has )?expired|bad credentials|gh auth login|gcloud auth login|aws (?:sso )?login)\b`)
	tooLargeRE   = regexp.MustCompile(`(?i)\b(too long|too large|exceeds|token limit|prompt is too long)\b`)

	// x: an offer, not an ask.
	offerRE = regexp.MustCompile(`(?i)\b(?:want|like) me to\b|\b(?:shall|should) I also\b`)

	// Y, in three parts: "Let me" not followed by "know", "I'll" and
	// the like not followed by a waiting verb, and the plain openers.
	workLead     = `^(?i)(?:(?:Now|Next|Then|Alright|OK|Okay|Right|Good|First|Also),?\s+)?`
	workLetMeRE  = regexp.MustCompile(workLead + `Let me `)
	workWillRE   = regexp.MustCompile(workLead + `(?:I(?:'?ll| will) |I'?m going to |Going to )`)
	workVerbRE   = regexp.MustCompile(workLead + `(?:Proceeding |Moving (?:on|to)\b|Continuing |Starting |Trying |Checking |Looking |Searching |Reading |Investigating |Running |Re-?running |Building |Rebuilding |Installing |Fetching |Applying |Fixing |Patching |Updating |Adding |Removing |Deleting |Importing |Refactoring |Rewriting |Writing |Grepping |Scanning |Wrapping |Switching |Testing |Verifying |Regenerating |Pushing |Pulling |Reviewing |Examining |Loading |Compiling |Parsing |Analyzing |Tracing |Exploring )`)
	notKnowRE    = regexp.MustCompile(`^(?i)know\b`)
	notWaitingRE = regexp.MustCompile(`^(?i)(?:need|require|wait|leave|hold|skip|stop)\b`)
	// X: the opener is followed by a condition, so it is not plain work.
	deferredRE = regexp.MustCompile(`(?i)\b(?:once |when |after |until |as soon as )(?:you|it|the|that|this|they)\b|\bagain in\b|\bcheck back\b|\bin ~?\d+\s*(?:s(?:ec(?:ond)?s?)?|m(?:in(?:ute)?s?)?|h(?:ours?|rs?)?)\b|\bthen\.?\s*$|\bwhichever you\b|\bhold(?:ing)? for your\b|\b(?:to|and) wait for\b|\bgive it (?:more |some )?time\b|\bif (?:you(?:'d| want| prefer| need|'re)?|that(?:'s| helps| works)?|useful|needed|helpful|desired)\b|\b(?:isn'?t|not|won'?t) going to work\b`)
	// Q, Z, te, ne, se, ie, re, oe, ae.
	agentsStatusRE = regexp.MustCompile(`^(?:(?:\*\*)?[1-9]\d* (?:agent|cron|task|fork|job|worker|PR|check)s? (?:in flight|remaining|active|still (?:running|working)|pending|running|launched)\b|(?:Continuous )?(?:[Ll]oop|[Cc]rons?|[Bb]abysit) (?:active|healthy|continuing|running|will keep|continues)\b|Waiting for (?:the )?(?:agent|cron|task|fork|worker|job|remaining|them)s?\b|Agents? will report back\b|Waiting\.?$)`)
	checkBackRE    = regexp.MustCompile(`^(?i)(?:I will|I'll|Will) (?:check back|re-?check|poll|look again|retry|re-?run|try again) (?:((?:when|once|after|until) )|in\b|again\b)`)
	yourRE         = regexp.MustCompile(`^(?i)your?\b`)
	cantProceedRE  = regexp.MustCompile(`^(?i)I (?:can(?:'?t|not)|am unable to) (?:proceed|continue|make (?:any )?progress|complete|fix this)\b`)
	givingUpRE     = regexp.MustCompile(`^(?i)(?:Giving up|I(?:'m| am) giving up|The task is not actionable)\b`)
	pushedRE       = regexp.MustCompile("^(?:Pushed (?:to `|`[0-9a-f]{7,})|Committed as `?[0-9a-f]{7,}\\b|Commit: `?[0-9a-f]{7,}\\b|(?:Opened|Created) PR #?\\d)")
	readyForRE     = regexp.MustCompile(`^Ready (?:for review|to (?:upload|merge|ship|land))\b`)
	verdictRE      = regexp.MustCompile(`^VERDICT: (?:PASS|FAIL)\b`)
	pleaseDoRE     = regexp.MustCompile("^Please (?:start|run|provide|grant|export|add|install|configure|give me|paste|point me|set (?:the |up |`?[A-Z][A-Z0-9_]+\\b))")
	stoppingRE     = regexp.MustCompile(`^(?i)(?:Stopping here|I've stopped here|Parked (?:the|this) branch|Paused here)(?:\.|$| —| -| until| pending| since| because)`)

	// T and le without their leading negative lookbehind (N), which
	// notNegated checks.
	approvalCore = `(?:awaiting|waiting (?:for|on)|pending|ready for)\s+your\s+(?:approval|confirmation|go[- ]ahead|ok(?:ay)?\b|sign[- ]?off|green light)`
	approvalRE   = regexp.MustCompile(`(?i)\b` + approvalCore)
	awaitingRE   = regexp.MustCompile(`(?i)\b(?:` + approvalCore + `|(?:awaiting|waiting (?:for|on)|pending)\s+(?:your\s+(?:feedback|input|decision|response|direction|guidance)|you\b|the user\b))`)
	negatedRE    = regexp.MustCompile("(?i)(?:[\"'“‘`]|\\b(?:not|no longer|nothing(?: is|['’]s)?|without|instead of|rather than|was|were|had been)\\s+|n['’]t\\s+)$")

	// w, de, ue, pe, ge, fe, he, be, me, ke, _e, Ee, Re.
	stillTail    = `(?:\*\*|\()?(?:(?:I['’]?m|I am|still|now|currently|just)\s+)*$`
	startsAskRE  = regexp.MustCompile(`(?i)^\s*(?:result:\s*)?` + stillTail)
	afterPunctRE = regexp.MustCompile(`(?i)(?:[:;,—–]|\s-|\s\()\s*` + stillTail)
	subjectRE    = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}\s]|\b(?:is|are|am|be|been|and|but|or)|['’](?:s|re|m))\s*` + stillTail)
	verbAfterRE  = regexp.MustCompile(`(?i)^\s+(?:will|would|is|are|was|were|has|have|had|can|should|gets?|go(?:es)?|stays?|shows?)\b`)
	sentenceRE   = regexp.MustCompile(`[.!?](?:\*\*|\))?\s+|\n`)
	sentenceEnd  = regexp.MustCompile(`[.!?](?:\*\*|\)|["'’”])*|\n`)
	clauseRE     = regexp.MustCompile(`(?i)[,;:—–(]|\s-\s|\b(?:and|but|so|while)\b`)
	blockLineRE  = regexp.MustCompile("^(?:```|~~~|[-+>|@]|[*•]\\s|\\d+[.)]\\s|#{1,6}\\s)|:(?:\\*\\*)?$")
	negationRE   = regexp.MustCompile(`(?i)\b(?:no|not|nothing|none|never|nobody|neither|nor)\b|n['’]t\b`)
	optionalRE   = regexp.MustCompile(`(?i)\bif you(?:['’]d like| want| prefer| like)\b|\bI can also\b|\bhappy to\b|\boptionally\b`)
	futureRE     = regexp.MustCompile(`(?i)\b(?:once|when|after|until|as soon as)\s+(?:it|the|that|this|they)\b|\b(?:will|['’]ll)\s+be\s+(?:ready|pending)\b`)
	repollRE     = regexp.MustCompile(`(?i)\bnext check\b|\bagain in\b|\bre-?poll|\bpoll(?:ing)? again\b|\bshepherding\b`)
	repollWhenRE = regexp.MustCompile(`(?i)\b(?:check(?:ing)? (?:back|again)|re-?check(?:ing)?|report(?:ing)?(?: back)?) (?:in|when|once|after)\b`)
	endsBoldRE   = regexp.MustCompile(`^\s*(?:\*\*|\))?\s*$`)
	readyRE      = regexp.MustCompile(`(?i)^ready\b`)
	asRE         = regexp.MustCompile(`(?i)\bas\s+$`)
	blankLineRE  = regexp.MustCompile(`\n[ \t]*\n`)
)

// inFence reports whether offset n of e lies inside an open code fence
// (``` or ~~~ at the start of a line, indented at most three spaces).
func inFence(e string, n int) bool {
	if n > len(e) {
		n = len(e)
	}
	var marker byte
	open := 0
	i := 0
	for i < n {
		a, b := indexFrom(e, "```", i), indexFrom(e, "~~~", i)
		c := a
		if a == -1 || (b != -1 && b < a) {
			c = b
		}
		if c == -1 || c >= n {
			break
		}
		u := e[c]
		r, g := c-1, 0
		for r >= 0 && e[r] == ' ' && g < 3 {
			r--
			g++
		}
		lineStart := r < 0 || e[r] == '\n'
		d := 3
		i = c + 3
		for i < len(e) && e[i] == u {
			i++
			d++
		}
		if !lineStart {
			continue
		}
		if open == 0 {
			marker, open = u, d
		} else if marker == u && d >= open {
			marker, open = 0, 0
		}
	}
	return open != 0
}

func indexFrom(s, sub string, from int) int {
	if from >= len(s) {
		return -1
	}
	if i := strings.Index(s[from:], sub); i >= 0 {
		return from + i
	}
	return -1
}

// marker is the last explicit failed/blocked marker in a text.
type marker struct {
	state      string
	capture    string
	index, end int
}

// lastMarker is Claude Code's V: n is the part of e that starts at t.
func lastMarker(e, n string, t int) *marker {
	var best *marker
	for _, c := range []struct {
		state string
		re    *regexp.Regexp
	}{{Failed, failedRE}, {Blocked, needsInputRE}, {Blocked, blockedRE}, {Blocked, imBlockedRE}} {
		for _, m := range c.re.FindAllStringSubmatchIndex(n, -1) {
			if inFence(e, t+m[0]) {
				continue
			}
			if best == nil || m[0] > best.index {
				best = &marker{state: c.state, capture: strings.TrimSpace(n[m[2]:m[3]]), index: m[0], end: m[1]}
			}
		}
	}
	return best
}

// around is the text around a match (Claude Code's v): before is the
// sentence so far, previous the sentence before it, after what follows
// up to the sentence's end, end the offset after that end.
type around struct {
	before, previous, after string
	end                     int
}

func contextOf(e string, start, stop int) around {
	from := start - 800
	if from < 0 {
		from = 0
	}
	t := e[from:start]
	cuts := sentenceRE.FindAllStringIndex(t, -1)
	a := around{before: t}
	if n := len(cuts); n > 0 {
		last := cuts[n-1]
		a.before = t[last[1]:]
		p := 0
		if n > 1 {
			p = cuts[n-2][1]
		}
		stopAt := last[0] + 1
		if p > stopAt {
			p = stopAt
		}
		a.previous = t[p:stopAt]
	}
	rest := e[stop:]
	a.after, a.end = rest, len(e)
	for _, m := range sentenceEnd.FindAllStringIndex(rest, -1) {
		// The end of a sentence is followed by whitespace or the end.
		if rest[m[0]:m[1]] == "\n" || m[1] == len(rest) || isSpace(rest[m[1]]) {
			a.after, a.end = rest[:m[0]], stop+m[1]
			break
		}
	}
	return a
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

// askKind is Claude Code's L: is the match an ask of the user?
func askKind(e string, start, stop int, a around) string {
	parts := clauseRE.Split(a.before, -1)
	last := parts[len(parts)-1]
	if negationRE.MatchString(last) || futureRE.MatchString(last+e[start:stop]) || optionalRE.MatchString(a.before) ||
		offerRE.MatchString(a.before) || (strings.HasSuffix(a.previous, "?") && offerRE.MatchString(a.previous)) {
		return "not-an-ask"
	}
	if repolls(e[start:]) {
		return "defer"
	}
	return "ask"
}

// repolls is Claude Code's Re: the session says it will look again
// itself ("checking back in 5 min", but not "… when you …").
func repolls(s string) bool {
	if repollRE.MatchString(s) {
		return true
	}
	for _, m := range repollWhenRE.FindAllStringIndex(s, -1) {
		if !strings.HasPrefix(s[m[1]:], " you") {
			return true
		}
	}
	return false
}

// findAsks returns the matches of re in e from offset from on that no
// negation, quote or past tense stands before (the lookbehind N).
func findAsks(re *regexp.Regexp, e string, from int) [][2]int {
	var out [][2]int
	for pos := from; pos <= len(e); {
		m := re.FindStringIndex(e[pos:])
		if m == nil {
			break
		}
		start, stop := pos+m[0], pos+m[1]
		if negatedRE.MatchString(e[:start]) {
			pos = start + 1
			continue
		}
		out = append(out, [2]int{start, stop})
		if stop == start {
			stop++
		}
		pos = stop
	}
	return out
}

// approvalAsk is Claude Code's S: an "awaiting your approval" that is
// the point of the text from offset n on. kind is "ask" (with needs),
// "stale" (the session went on after it) or "".
func approvalAsk(e string, n int) (kind, needs string) {
	stale := false
	for _, m := range findAsks(approvalRE, e, n) {
		start, stop := m[0], m[1]
		if inFence(e, start) {
			continue
		}
		a := contextOf(e, start, stop)
		lead := startsAskRE.MatchString(a.before) ||
			(endsBoldRE.MatchString(a.after) && (afterPunctRE.MatchString(a.before) ||
				(readyRE.MatchString(e[start:stop]) && !asRE.MatchString(a.before))))
		if !lead {
			continue
		}
		switch askKind(e, start, stop, a) {
		case "not-an-ask":
			continue
		case "defer":
			return "", ""
		}
		if wentOn(e, start) {
			stale = true
			continue
		}
		d := strings.TrimSpace(e[start:a.end])
		if strings.HasSuffix(d, "**") && len(strings.Split(d, "**"))%2 == 0 {
			d = d[:len(d)-2]
		} else if strings.HasSuffix(d, ")") && strings.Count(d, ")") > strings.Count(d, "(") {
			d = d[:len(d)-1]
		}
		return "ask", Clip(d, TextMax)
	}
	if stale {
		return "stale", ""
	}
	return "", ""
}

// wentOn is Claude Code's J: after the ask at n there is a blank line
// and then prose (not a list, a table, a heading or a code block).
func wentOn(e string, n int) bool {
	m := blankLineRE.FindStringIndex(e[n:])
	if m == nil {
		return false
	}
	s := n + m[0] + 1
	for _, line := range strings.Split(e[s:], "\n") {
		o := s
		s += len(line) + 1
		l := strings.TrimSpace(line)
		if l != "" && !blockLineRE.MatchString(l) && !inFence(e, o) {
			return true
		}
	}
	return false
}

func verdict(branch, state, tempo, detail string) *Verdict {
	return &Verdict{Branch: branch, State: state, Tempo: tempo, Detail: detail}
}

func blockedOn(branch, needs string) *Verdict {
	return &Verdict{Branch: branch, State: Blocked, Tempo: TempoBlocked, Needs: needs, Detail: needs}
}

func lastIndexMax(s string, subs ...string) int {
	best := -1
	for _, sub := range subs {
		if i := strings.LastIndex(s, sub); i > best {
			best = i
		}
	}
	return best
}

// working reports Claude Code's Y: the closing opens with a verb of
// work in progress ("Let me …", "I'll …", "Running …").
func working(r string) bool {
	if m := workLetMeRE.FindStringIndex(r); m != nil {
		return !notKnowRE.MatchString(r[m[1]:])
	}
	if m := workWillRE.FindStringIndex(r); m != nil {
		return !notWaitingRE.MatchString(r[m[1]:])
	}
	return workVerbRE.MatchString(r)
}

// Preclassify returns the verdict the text's markers give, or nil.
func Preclassify(text string) *Verdict {
	t := strings.TrimSpace(text)
	if t == "" {
		return nil
	}
	s := lastChars(t, 800)
	off := len(t) - len(s)

	// The last "result: …" line outside a code fence.
	var res []int
	for _, m := range resultRE.FindAllStringSubmatchIndex(s, -1) {
		if !inFence(t, off+m[0]) {
			res = m
		}
	}
	o, l := s, off
	if res != nil {
		o, l = s[res[1]:], off+res[1]
	}
	mark := lastMarker(t, o, l)
	if res != nil && mark == nil {
		a := Clip(s[res[2]:res[3]], TextMax)
		for _, m := range nextRE.FindAllStringIndex(o, -1) {
			if !inFence(t, l+m[0]) {
				v := verdict("result-then-next", Working, TempoIdle, a)
				v.Result = a
				return v
			}
		}
		switch kind, needs := approvalAsk(t, off+res[0]); kind {
		case "stale":
			return nil
		case "ask":
			return &Verdict{Branch: "result-approval-ask", State: Blocked, Tempo: TempoBlocked, Needs: needs, Detail: a}
		}
		v := verdict("result-marker", Done, TempoIdle, a)
		v.Result = a
		return v
	}
	if mark != nil && mark.state == Failed {
		return verdict("failed-marker", Failed, TempoIdle, Clip(mark.capture, TextMax))
	}
	if mark != nil && mark.state == Blocked {
		paragraphs := 0
		for _, p := range paragraphRE.Split(o[mark.end:], -1) {
			if strings.TrimSpace(p) != "" {
				paragraphs++
			}
		}
		if paragraphs >= 3 {
			return nil
		}
		if !nothingRE.MatchString(o) {
			return blockedOn("blocked-marker", Clip(mark.capture, TextMax))
		}
		if res != nil {
			p := Clip(s[res[2]:res[3]], TextMax)
			v := verdict("blocked-disclaimed", Done, TempoIdle, p)
			v.Result = p
			return v
		}
		return nil
	}
	// A closing question.
	if trailingQRE.MatchString(s) && utf16Len(trailingQCut.ReplaceAllString(s, "")) >= 4 {
		a := lastIndexMax(s, "\n", ". ", "! ", "? ")
		if !inFence(t, off+a) {
			p := Clip(strings.TrimSpace(s[a+1:]), TextMax)
			if offerRE.MatchString(p) {
				return nil
			}
			return blockedOn("trailing-q", p)
		}
	}
	// The last sentence.
	u := lastIndexMax(s, ". ", "! ", "? ", "\n")
	if u < 0 {
		u = 0
	}
	r := leadPunctRE.ReplaceAllString(s[u:], "")
	fenced := inFence(t, off+u)
	if m := waitExtRE.FindString(r); m != "" && !fenced {
		return verdict("wait-external", Working, TempoIdle, Clip(m, TextMax))
	}
	passive := false
	if !fenced {
		for _, m := range findAsks(awaitingRE, r, 0) {
			a := contextOf(r, m[0], m[1])
			switch askKind(r, m[0], m[1], a) {
			case "not-an-ask":
				continue
			case "defer":
				return nil
			}
			if !subjectRE.MatchString(a.before) && verbAfterRE.MatchString(a.after) {
				passive = true
				continue
			}
			return blockedOn("awaiting-user", Clip(strings.TrimSpace(r[m[0]:]), TextMax))
		}
		if m := askVerbRE.FindStringIndex(r); m != nil {
			return blockedOn("ask-verb", Clip(strings.TrimSpace(r[m[0]:]), TextMax))
		}
		if authProseRE.MatchString(r) {
			return &Verdict{Branch: "auth-prose", State: Blocked, Tempo: TempoBlocked, Needs: Clip(r, TextMax), Detail: "authentication required"}
		}
	}
	plain := !fenced && !passive
	rc := Clip(r, TextMax)
	if plain && working(r) && !deferredRE.MatchString(r) {
		return verdict("working-verb", Working, TempoActive, rc)
	}
	if plain && agentsStatusRE.MatchString(r) {
		return verdict("agents-status", Working, TempoIdle, rc)
	}
	if plain {
		if m := checkBackRE.FindStringSubmatchIndex(r); m != nil && (m[2] < 0 || !yourRE.MatchString(r[m[1]:])) {
			return verdict("will-check-back", Working, TempoIdle, rc)
		}
	}
	if !fenced && cantProceedRE.MatchString(r) {
		return blockedOn("cant-proceed", rc)
	}
	if plain && givingUpRE.MatchString(r) {
		return verdict("giving-up", Failed, TempoIdle, rc)
	}
	if plain && pushedRE.MatchString(r) {
		v := verdict("pushed-committed", Done, TempoIdle, rc)
		v.Result = rc
		return v
	}
	if plain && readyForRE.MatchString(r) {
		return verdict("ready-for", Done, TempoIdle, rc)
	}
	if plain && verdictRE.MatchString(r) {
		v := verdict("verdict-marker", Done, TempoIdle, rc)
		v.Result = rc
		return v
	}
	if !fenced && pleaseDoRE.MatchString(r) {
		return blockedOn("please-do-x", rc)
	}
	if !fenced && stoppingRE.MatchString(r) {
		return blockedOn("stopping-here", rc)
	}
	if kind, needs := approvalAsk(t, off); kind == "ask" {
		return blockedOn("leading-approval-ask", needs)
	}
	return nil
}
