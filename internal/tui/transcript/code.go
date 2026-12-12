package transcript

import (
	"strings"
	"sync"
	"sync/atomic"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// highlight splits code into lines of spans coloured by the chroma lexer
// for lang. An unknown or empty language (or a lexer error) gives plain
// lines. Only keyword, function, string, number, builtin and comment
// classes are coloured, with the theme's Code* tokens.
//
// REND-04: the lexer result is cached (theme-independent, applied with
// the current theme), and a large block is lexed off the render path:
// it renders plain until the worker is done, then HighlightNotify asks
// for a repaint and the blocks that showed it plain render again.
func highlight(code, lang string, th *theme.Theme) [][]span {
	code = strings.TrimSuffix(code, "\n")
	rawLines := strings.Split(code, "\n")
	plain := func() [][]span {
		out := make([][]span, len(rawLines))
		for i, l := range rawLines {
			out[i] = []span{{text: l}}
		}
		return out
	}
	lang = strings.ToLower(strings.TrimSpace(lang))
	if i := strings.IndexAny(lang, " \t{,"); i >= 0 { // "go {.numberLines}"
		lang = lang[:i]
	}
	if lang == "" {
		return plain()
	}
	lx := lexers.Get(lang)
	if lx == nil {
		return plain()
	}
	toks, ok := hlTokens(lx, lang, code, len(rawLines))
	if !ok {
		return plain()
	}
	out := make([][]span, len(toks))
	for i, l := range toks {
		for _, t := range l {
			sp := theme.Spec{}
			if t.coloured {
				sp = th.Spec(t.tok)
			}
			out[i] = append(out[i], span{text: t.text, sp: sp})
		}
	}
	return out
}

// codeTok is one lexed piece of a code line: its text and theme token.
type codeTok struct {
	text     string
	tok      theme.Token
	coloured bool
}

// lex tokenises code into lines of theme tokens (nil on a lexer error).
func lex(lx chroma.Lexer, code string, lines int) [][]codeTok {
	it, err := chroma.Coalesce(lx).Tokenise(nil, code)
	if err != nil {
		return nil
	}
	out := make([][]codeTok, 1, lines)
	for tok := it(); tok != chroma.EOF; tok = it() {
		t, coloured := codeToken(tok.Type)
		parts := strings.Split(tok.Value, "\n")
		for i, p := range parts {
			if i > 0 {
				out = append(out, nil)
			}
			if p != "" {
				out[len(out)-1] = append(out[len(out)-1], codeTok{text: p, tok: t, coloured: coloured})
			}
		}
	}
	// Lexers may add a final newline; keep exactly the source's lines.
	for len(out) > lines {
		out = out[:len(out)-1]
	}
	for len(out) < lines {
		out = append(out, nil)
	}
	return out
}

// AsyncHighlightBytes is the size from which a code block is lexed off
// the render path (smaller blocks lex inline: it costs less than a
// frame).
var AsyncHighlightBytes = 8 << 10

// hlCacheMax bounds the lexer cache (entries).
const hlCacheMax = 512

var (
	hlMu      sync.Mutex
	hlCache   = map[string][][]codeTok{}
	hlOrder   []string
	hlPending = map[string]bool{}
	hlFailed  = map[string]bool{}
	// hlGen grows when a background lex lands; hlWaits counts renders
	// that showed a block plain while its lex was pending.
	hlGen    atomic.Uint64
	hlWaits  atomic.Uint64
	hlNotify atomic.Pointer[func()]
)

// SetHighlightNotify installs the function a finished background lex
// calls to ask for a repaint (nil: every block is lexed inline, as in
// tests and the linear renderer).
func SetHighlightNotify(f func()) {
	if f == nil {
		hlNotify.Store(nil)
		return
	}
	hlNotify.Store(&f)
}

// hlTokens returns the lexed lines of code, from the cache, inline, or
// (large blocks, with a notifier) from a background worker: ok is false
// while it runs and after a lexer error.
func hlTokens(lx chroma.Lexer, lang, code string, lines int) ([][]codeTok, bool) {
	key := lang + "\x00" + code
	hlMu.Lock()
	if t, ok := hlCache[key]; ok {
		hlMu.Unlock()
		return t, true
	}
	if hlFailed[key] {
		hlMu.Unlock()
		return nil, false
	}
	notify := hlNotify.Load()
	if len(code) < AsyncHighlightBytes || notify == nil {
		hlMu.Unlock()
		t := lex(lx, code, lines)
		hlStore(key, t)
		return t, t != nil
	}
	if !hlPending[key] {
		hlPending[key] = true
		go func() {
			var t [][]codeTok
			defer func() {
				if recover() != nil {
					t = nil // a lexer bug leaves the block plain, never the TUI down
				}
				hlStore(key, t)
				hlGen.Add(1)
				(*notify)()
			}()
			t = lex(lx, code, lines)
		}()
	}
	hlMu.Unlock()
	hlWaits.Add(1)
	return nil, false
}

func hlStore(key string, t [][]codeTok) {
	hlMu.Lock()
	defer hlMu.Unlock()
	delete(hlPending, key)
	if t == nil {
		hlFailed[key] = true
		return
	}
	if _, ok := hlCache[key]; !ok {
		hlOrder = append(hlOrder, key)
	}
	hlCache[key] = t
	for len(hlOrder) > hlCacheMax {
		delete(hlCache, hlOrder[0])
		hlOrder = hlOrder[1:]
	}
}

// hlMark is taken before a render: hlStale reports whether that render
// showed a block plain while its lex ran and the lex has landed since.
type hlMark struct{ gen, waits uint64 }

func hlNow() hlMark { return hlMark{gen: hlGen.Load(), waits: hlWaits.Load()} }

// waited reports whether a render since the mark showed a pending block.
func (h hlMark) waited() bool { return hlWaits.Load() != h.waits }

// stale reports whether a background lex landed since the mark.
func (h hlMark) stale() bool { return hlGen.Load() != h.gen }

// codeToken maps a chroma token type to a theme token.
func codeToken(t chroma.TokenType) (theme.Token, bool) {
	switch {
	case t.InCategory(chroma.Comment):
		return theme.CodeComment, true
	case t.InCategory(chroma.Keyword):
		return theme.CodeKeyword, true
	case t == chroma.NameFunctionMagic, t.InSubCategory(chroma.NameBuiltin):
		return theme.CodeBuiltin, true
	case t.InSubCategory(chroma.NameFunction):
		return theme.CodeFunction, true
	case t.InSubCategory(chroma.LiteralString):
		return theme.CodeString, true
	case t.InSubCategory(chroma.LiteralNumber):
		return theme.CodeNumber, true
	case t == chroma.GenericInserted:
		return theme.DiffAddedMarker, true
	case t == chroma.GenericDeleted:
		return theme.DiffRemovedMarker, true
	}
	return 0, false
}
