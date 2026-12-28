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
// lines. The tokens are sorted into Claude Code's syntax classes
// (hlscope.go) and coloured with the theme's Code* tokens; a span keeps
// its class, which a diff row colours with its own palette.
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
	lang = codeLang(lang)
	if lang == "" {
		return plain()
	}
	lx := lexers.Get(lang)
	if lx == nil {
		return plain()
	}
	it, err := lx.Tokenise(nil, code)
	if err != nil {
		return plain()
	}
	cl := newScopeClassifier(lx.Config().Name)
	toks := it.Tokens()
	if cl.js {
		// highlight.js's JavaScript colours a called function's name;
		// chroma has no token for it: a name right before "(".
		for i := 0; i+1 < len(toks); i++ {
			if toks[i].Type == chroma.NameOther && strings.HasPrefix(toks[i+1].Value, "(") {
				toks[i].Type = chroma.NameFunction
			}
		}
	}
	out := make([][]span, 1, len(rawLines))
	for _, tok := range toks {
		for _, piece := range cl.token(tok.Type, tok.Value) {
			sp := scopeSpec(piece.scope, th)
			parts := strings.Split(piece.text, "\n")
			for i, p := range parts {
				if i > 0 {
					out = append(out, nil)
					cl.newline()
				}
				if p == "" {
					continue
				}
				row := out[len(out)-1]
				if n := len(row); n > 0 && row[n-1].scope == piece.scope {
					row[n-1].text += p // neighbours of one class are one span
				} else {
					row = append(row, span{text: p, sp: sp, scope: piece.scope})
				}
				out[len(out)-1] = row
			}
		}
	}
	// Lexers may add a final newline; keep exactly the source's lines.
	for len(out) > len(rawLines) {
		out = out[:len(out)-1]
	}
	for len(out) < len(rawLines) {
		out = append(out, nil)
	}
	return out
}

// codeLang is the language of a fence's info string: lower case, up to
// the first blank, brace or comma ("go {.numberLines}").
func codeLang(lang string) string {
	lang = strings.ToLower(strings.TrimSpace(lang))
	if i := strings.IndexAny(lang, " \t{,"); i >= 0 {
		lang = lang[:i]
	}
	return lang
}

// codeLexerKnown reports whether a fence's language has a lexer (a
// block without one is plain and needs no highlighting).
func codeLexerKnown(lang string) bool {
	lang = codeLang(lang)
	if lang == "" {
		return false
	}
	if v, ok := knownLexers.Load(lang); ok {
		return v.(bool)
	}
	known := lexers.Get(lang) != nil // slow for an unknown name: cached
	if knownLexerCount.Add(1) > 4096 {
		knownLexers.Clear()
		knownLexerCount.Store(0)
	}
	knownLexers.Store(lang, known)
	return known
}

var (
	knownLexers     sync.Map // language → bool
	knownLexerCount atomic.Int64
)
