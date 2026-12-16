package transcript

import (
	"strings"
	"sync"
	"sync/atomic"

	"github.com/alecthomas/chroma/v2"
	"github.com/sxh-io/sxh/internal/tui/theme"
	lexers "github.com/sxh-io/sxh/internal/tui/transcript/chromalex"
)

// highlight splits code into lines of spans coloured by the chroma lexer
// for lang. An unknown or empty language (or a lexer error) gives plain
// lines. Only keyword, function, string, number, builtin and comment
// classes are coloured, with the theme's Code* tokens.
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
	it, err := chroma.Coalesce(lx).Tokenise(nil, code)
	if err != nil {
		return plain()
	}
	out := make([][]span, 1, len(rawLines))
	for tok := it(); tok != chroma.EOF; tok = it() {
		sp := theme.Spec{}
		if t, ok := codeToken(tok.Type); ok {
			sp = th.Spec(t)
		}
		parts := strings.Split(tok.Value, "\n")
		for i, p := range parts {
			if i > 0 {
				out = append(out, nil)
			}
			if p != "" {
				out[len(out)-1] = append(out[len(out)-1], span{text: p, sp: sp})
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
