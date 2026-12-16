package transcript

import (
	"strings"
	"sync"
	"sync/atomic"

	"github.com/sxh-io/sxh/internal/tui/theme"
	lexers "github.com/sxh-io/sxh/internal/tui/transcript/chromalex"
)

// Diff highlighting off the render path (REND-04). Highlighting a line
// costs milliseconds (chroma), so a 2,000-line diff took seconds a frame
// when every frame highlighted it (side diff panel, measured 2026-12-09).
// Hunks are highlighted once, by a background worker, and cached: a
// frame draws a hunk plain until its colours are ready, and the worker
// then asks for a redraw (SetHighlightNotify). Without a notifier (tests,
// one-shot rendering) hunks are highlighted on the spot.

// hlKey is one hunk to highlight: its lines (the new side), the lexer
// and the theme.
type hlKey struct {
	lexer string
	code  string // the lines, "\n"-joined
	th    *theme.Theme
	// block: a fenced code block, highlighted as one text (a diff hunk
	// is highlighted line by line); lexer is then the fence's language.
	block bool
}

// hlGen counts the hunks the worker highlighted: rendered blocks are
// drawn again when it changes.
var hlGen atomic.Uint64

// hlCacheMax bounds the cache of highlighted hunks.
const hlCacheMax = 1024

var hl = struct {
	mu     sync.Mutex
	done   map[hlKey][][]span
	queued map[hlKey]bool
	jobs   chan hlKey
	notify func()
	lexers map[string]string
}{done: map[hlKey][][]span{}, queued: map[hlKey]bool{}, lexers: map[string]string{}}

// SetHighlightNotify moves diff highlighting to a background worker that
// calls notify when hunks were highlighted (the app sends itself a
// HighlightReadyMsg). nil highlights on the render path again.
func SetHighlightNotify(notify func()) {
	hl.mu.Lock()
	defer hl.mu.Unlock()
	hl.notify = notify
	if notify != nil && hl.jobs == nil {
		hl.jobs = make(chan hlKey, 4096)
		go hlWorker(hl.jobs)
	}
}

// HighlightReadyMsg tells the app that highlighted hunks are ready: the
// frame is redrawn (rendered blocks see the new generation).
type HighlightReadyMsg struct{}

func hlWorker(jobs <-chan hlKey) {
	for k := range jobs {
		rows := highlightLines(k)
		hl.mu.Lock()
		storeHL(k, rows)
		hlGen.Add(1)
		delete(hl.queued, k)
		idle := len(hl.queued) == 0
		notify := hl.notify
		hl.mu.Unlock()
		if idle && notify != nil {
			notify() // once the queue is empty: one redraw per burst
		}
	}
}

func storeHL(k hlKey, rows [][]span) {
	if len(hl.done) >= hlCacheMax {
		clear(hl.done)
	}
	hl.done[k] = rows
}

// highlightLines highlights each line of the hunk on its own, as a diff
// row is (a line out of its file has no multi-line context).
func highlightLines(k hlKey) [][]span {
	if k.block {
		return highlight(k.code, k.lexer, k.th)
	}
	lines := strings.Split(k.code, "\n")
	out := make([][]span, len(lines))
	for i, l := range lines {
		out[i] = lineSpans(l, k.lexer, k.th)
	}
	return out
}

// lineSpans is one line of code highlighted with the named lexer.
func lineSpans(line, lexer string, th *theme.Theme) []span {
	if lexer == "" || strings.TrimSpace(line) == "" {
		return []span{plainSpan(line)}
	}
	rows := highlight(line, lexer, th)
	if len(rows) != 1 || len(rows[0]) == 0 {
		return []span{plainSpan(line)}
	}
	return rows[0]
}

// hunkSpans returns the highlighted lines of a hunk of the file named
// file, and false while they are being highlighted (the caller draws
// them plain).
func hunkSpans(lines []string, file string, th *theme.Theme) ([][]span, bool) {
	lexer := diffLexerName(file)
	if lexer == "" {
		rows := make([][]span, len(lines))
		for i, l := range lines {
			rows[i] = []span{plainSpan(l)}
		}
		return rows, true
	}
	k := hlKey{lexer: lexer, code: strings.Join(lines, "\n"), th: th}
	hl.mu.Lock()
	if rows, ok := hl.done[k]; ok {
		hl.mu.Unlock()
		return rows, true
	}
	if hl.notify == nil {
		hl.mu.Unlock()
		rows := highlightLines(k)
		hl.mu.Lock()
		storeHL(k, rows)
		hl.mu.Unlock()
		return rows, true
	}
	if !hl.queued[k] {
		select {
		case hl.jobs <- k:
			hl.queued[k] = true
		default: // the queue is full: asked again at the next frame
		}
	}
	hl.mu.Unlock()
	return nil, false
}

// codeBlockSpans is a fenced code block of an assistant message as
// highlighted lines (REND-04: off the render path, like the diffs). It
// reports false while the worker has not highlighted it yet: the caller
// draws the block plain, and the frame is drawn again when the colours
// are ready (the block cache key carries hlGen). A live block (the open
// end of a streaming message, whose text changes with every delta) is
// never queued: it is plain until its fence closes, unless the same
// text is already highlighted. Without a notifier (tests, one-shot
// rendering) the block is highlighted on the spot.
func codeBlockSpans(code, lang string, th *theme.Theme, live bool) ([][]span, bool) {
	k := hlKey{lexer: lang, code: code, th: th, block: true}
	hl.mu.Lock()
	if rows, ok := hl.done[k]; ok {
		hl.mu.Unlock()
		return rows, true
	}
	if hl.notify == nil {
		hl.mu.Unlock()
		return highlight(code, lang, th), true
	}
	if !live && !hl.queued[k] {
		select {
		case hl.jobs <- k:
			hl.queued[k] = true
		default: // the queue is full: asked again at the next frame
		}
	}
	hl.mu.Unlock()
	return nil, false
}

// HighlightGen counts the hunks the background worker highlighted.
func HighlightGen() uint64 { return hlGen.Load() }

// HighlightHunk is hunkSpans for the side diff panel: the hunk's lines
// as segments, and false while they are being highlighted.
func HighlightHunk(lines []string, file string, th *theme.Theme) ([][]Segment, bool) {
	rows, ok := hunkSpans(lines, file, th)
	if !ok {
		return nil, false
	}
	out := make([][]Segment, len(rows))
	for i, r := range rows {
		segs := make([]Segment, len(r))
		for j, s := range r {
			segs[j] = Segment{Text: s.text, Spec: s.sp}
		}
		out[i] = segs
	}
	return out, true
}

// diffLexerName names the chroma lexer of a file ("" = none), cached:
// matching a name against every lexer's patterns is slow.
func diffLexerName(file string) string {
	hl.mu.Lock()
	name, ok := hl.lexers[file]
	hl.mu.Unlock()
	if ok {
		return name
	}
	if lx := lexers.Match(file); lx != nil {
		name = lx.Config().Name
	} else if lx := lexers.Get(file); lx != nil {
		name = lx.Config().Name
	}
	hl.mu.Lock()
	if len(hl.lexers) > 4096 {
		clear(hl.lexers)
	}
	hl.lexers[file] = name
	hl.mu.Unlock()
	return name
}
