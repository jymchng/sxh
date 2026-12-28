package transcript

import (
	"regexp"
	"strings"

	"github.com/alecthomas/chroma/v2"
)

// Claude Code's highlight.js grammars and chroma's lexers cut a source
// differently: chroma has no token for a called function, a class
// reference, an object key or a parameter, and names many words
// otherwise. A refiner goes over a language's chroma tokens before they
// are sorted into scopes (hlscope.go) and gives the tokens that need it
// the class highlight.js gives them, as seen live in Claude Code 2.1.358
// (testdata/cc-2.1.358-syntax, TestSyntaxAsClaudeCode).

// forced is a token type that carries its class: classify returns it.
func forced(sc hlScope) chroma.TokenType { return tokForced - chroma.TokenType(sc) }

const (
	tokForced chroma.TokenType = -20000
	// tokDeclFunc is a declared function's name whose parameter list
	// follows; tokPlain a token with no class.
	tokDeclFunc chroma.TokenType = -19000
	tokPlain    chroma.TokenType = -19001
	// tokDeclClass is a class's name whose parameter list follows (a
	// Java record).
	tokDeclClass chroma.TokenType = -19002
	// tokDeclTitle is a declared name of no kind whose parameter list
	// follows (a C++ function).
	tokDeclTitle chroma.TokenType = -19003
)

// refiners by chroma lexer name, lower case.
var refiners = map[string]func([]chroma.Token) []chroma.Token{
	"javascript": func(t []chroma.Token) []chroma.Token { return refineJS(t, false) },
	"react":      func(t []chroma.Token) []chroma.Token { return refineJS(t, false) },
	"typescript": func(t []chroma.Token) []chroma.Token { return refineJS(t, true) },
	"tsx":        func(t []chroma.Token) []chroma.Token { return refineJS(t, true) },
	"c#":         refineCS,
	"java":       refineJava,
	"rust":       refineRust,
	"c":          func(t []chroma.Token) []chroma.Token { return refineC(t, false) },
	"c++":        func(t []chroma.Token) []chroma.Token { return refineC(t, true) },
}

func refineTokens(lexer string, toks []chroma.Token) []chroma.Token {
	if f := refiners[strings.ToLower(lexer)]; f != nil {
		return f(toks)
	}
	return toks
}

func hlWords(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

func isCode(t chroma.TokenType) bool {
	return !t.InCategory(chroma.Comment) && !t.InSubCategory(chroma.LiteralString) && !t.InSubCategory(chroma.LiteralNumber) && t > tokDeclFunc
}

// splitTokens cuts the code tokens that match re into its matches and
// the text between them (a lexer may give "JSON.parse" or "tags?" as
// one token).
func splitTokens(toks []chroma.Token, re *regexp.Regexp) []chroma.Token {
	out := make([]chroma.Token, 0, len(toks))
	for _, t := range toks {
		if !isCode(t.Type) {
			out = append(out, t)
			continue
		}
		pos := 0
		for _, m := range re.FindAllStringIndex(t.Value, -1) {
			if m[0] > pos {
				out = append(out, chroma.Token{Type: between(t.Type, len(re.FindAllStringIndex(t.Value, 2)) > 1), Value: t.Value[pos:m[0]]})
			}
			out = append(out, chroma.Token{Type: t.Type, Value: t.Value[m[0]:m[1]]})
			pos = m[1]
		}
		if pos < len(t.Value) {
			out = append(out, chroma.Token{Type: t.Type, Value: t.Value[pos:]})
		}
	}
	return out
}

// between is the type of the text between the words of a token cut in
// several: it is punctuation, whatever the lexer took the whole for.
func between(t chroma.TokenType, several bool) chroma.TokenType {
	if several {
		return chroma.Punctuation
	}
	return t
}

// nextText is the text right after token i (no blank between), prevWord
// the last non-blank token before it.
func nextText(toks []chroma.Token, i int) string {
	for j := i + 1; j < len(toks); j++ {
		if toks[j].Value != "" {
			return toks[j].Value
		}
	}
	return ""
}

func prevSolid(toks []chroma.Token, i int) string {
	for j := i - 1; j >= 0; j-- {
		if v := strings.TrimSpace(toks[j].Value); v != "" {
			return v
		}
	}
	return ""
}

func nextSolid(toks []chroma.Token, i int) string {
	for j := i + 1; j < len(toks); j++ {
		if v := strings.TrimSpace(toks[j].Value); v != "" {
			return v
		}
	}
	return ""
}

var (
	identRE = regexp.MustCompile(`[A-Za-z_$][A-Za-z0-9_$]*`)
	// highlight.js's CLASS_REFERENCE: Float32Array, CSSFactory, FPs and
	// JSON; a single letter or an upper-case constant is not one.
	jsClassRE = regexp.MustCompile(`^(JSON|[A-Z][a-z]+([A-Z][a-z]*|\d)*|[A-Z]{2,}([A-Z][a-z]+|\d)+([A-Z][a-z]*)*|[A-Z]{2,}[a-z]+([A-Z][a-z]+|\d)*([A-Z][a-z]*)*)$`)

	jsKeywords = hlWords(`as in of if for while finally var new function do return void else break catch instanceof with throw
		case default try switch continue typeof delete let yield const class debugger async await static import from export
		extends get set using`)
	tsKeywords = hlWords(`type interface public private protected implements declare abstract readonly enum override satisfies
		namespace module keyof is infer asserts accessor`)
	jsLiterals = hlWords(`true false null undefined NaN Infinity`)
	tsTypes    = hlWords(`any void number boolean string object never symbol bigint unknown`)
	jsVarLang  = hlWords(`this super arguments`)
)

// refineJS: JavaScript and TypeScript as highlight.js's grammar colours
// them. A word after a dot is a property, never a keyword; a name right
// before "(" is a function; a name right before ":" is an attr (an
// object key, a typed member or parameter); a capitalised name is a
// class.
func refineJS(in []chroma.Token, ts bool) []chroma.Token {
	toks := splitTokens(in, identRE)
	for i := range toks {
		t := &toks[i]
		if !isCode(t.Type) || !identRE.MatchString(t.Value) || identRE.FindString(t.Value) != t.Value {
			if t.Type == chroma.KeywordDeclaration && strings.HasPrefix(t.Value, "@") {
				t.Type = chroma.NameDecorator
			}
			continue
		}
		w := t.Value
		prev, next := prevSolid(toks, i), nextText(toks, i)
		afterDot := prev == "." || strings.HasSuffix(prev, "?.")
		call := strings.HasPrefix(next, "(")
		switch {
		case prev == "@":
			t.Type = chroma.NameDecorator
		case !afterDot && jsVarLang[w]:
			t.Type = chroma.NameBuiltinPseudo
		case !afterDot && jsLiterals[w]:
			t.Type = chroma.KeywordConstant
		case !afterDot && ts && tsTypes[w] && w != "void":
			t.Type = chroma.NameBuiltin
		case !afterDot && (jsKeywords[w] || ts && tsKeywords[w]) && !((w == "get" || w == "set" || w == "from" || w == "as" || w == "of" || w == "type" || w == "is") && (call || strings.HasPrefix(strings.TrimSpace(next), "=") || strings.HasPrefix(next, ":"))):
			if w == "function" {
				t.Type = chroma.KeywordDeclaration
			} else {
				t.Type = chroma.Keyword
			}
		case jsClassRE.MatchString(w):
			t.Type = chroma.NameClass
		case prev == "function":
			if call {
				t.Type = tokDeclFunc
			} else {
				t.Type = tokPlain // "function parse<T>(": the generics hide the name
			}
		case w == "constructor" && call:
			t.Type = tokDeclFunc
		case call:
			t.Type = chroma.NameFunction
		case strings.HasPrefix(next, ":") || strings.HasPrefix(next, "?:") || strings.HasPrefix(next, "?") && i+2 < len(toks) && strings.HasPrefix(toks[i+2].Value, ":"):
			t.Type = chroma.NameAttribute
		default:
			t.Type = tokPlain
		}
	}
	return toks
}

// splitBy cuts the tokens f accepts at the matches of re; a match gets
// the type match, the rest keeps the token's.
func splitBy(toks []chroma.Token, re *regexp.Regexp, accept func(chroma.Token) bool, match chroma.TokenType) []chroma.Token {
	out := make([]chroma.Token, 0, len(toks))
	for _, t := range toks {
		if !accept(t) {
			out = append(out, t)
			continue
		}
		pos := 0
		for _, m := range re.FindAllStringIndex(t.Value, -1) {
			if m[0] > pos {
				out = append(out, chroma.Token{Type: t.Type, Value: t.Value[pos:m[0]]})
			}
			out = append(out, chroma.Token{Type: match, Value: t.Value[m[0]:m[1]]})
			pos = m[1]
		}
		if pos < len(t.Value) {
			out = append(out, chroma.Token{Type: t.Type, Value: t.Value[pos:]})
		}
	}
	return out
}

// splitInterpolation cuts "{name}" out of the string tokens f accepts:
// the braces become interpolation marks and the text between them code.
func splitInterpolation(toks []chroma.Token, re *regexp.Regexp, accept func(chroma.Token) bool) []chroma.Token {
	out := make([]chroma.Token, 0, len(toks))
	for _, t := range toks {
		if !accept(t) {
			out = append(out, t)
			continue
		}
		pos := 0
		for _, m := range re.FindAllStringSubmatchIndex(t.Value, -1) {
			if m[0] > pos {
				out = append(out, chroma.Token{Type: t.Type, Value: t.Value[pos:m[0]]})
			}
			out = append(out,
				chroma.Token{Type: chroma.LiteralStringInterpol, Value: t.Value[m[0]:m[2]]},
				chroma.Token{Type: tokPlain, Value: t.Value[m[2]:m[3]]},
				chroma.Token{Type: chroma.LiteralStringInterpol, Value: t.Value[m[3]:m[1]]})
			pos = m[1]
		}
		if pos < len(t.Value) {
			out = append(out, chroma.Token{Type: t.Type, Value: t.Value[pos:]})
		}
	}
	return out
}

var (
	bracesRE = regexp.MustCompile(`\{([^{}]*)\}`)
	xmlDocRE = regexp.MustCompile(`^\s*///|</?[A-Za-z][^>]*>`)
)

// refineCS: C#. The simple types are built-ins, "var" a keyword; the
// names after "namespace", "class" and a class's colon are titles; the
// marks and tags of a documentation comment have a class of their own;
// "{name}" in a $"string" is an interpolation.
func refineCS(in []chroma.Token) []chroma.Token {
	toks := splitBy(in, regexp.MustCompile(`\?$`), func(t chroma.Token) bool { return t.Type == chroma.KeywordType }, tokPlain)
	toks = splitBy(toks, xmlDocRE, func(t chroma.Token) bool { return t.Type == chroma.CommentSpecial }, forced(scDocTag))
	toks = splitInterpolation(toks, bracesRE, func(t chroma.Token) bool {
		return t.Type.InSubCategory(chroma.LiteralString) && strings.HasPrefix(t.Value, "$")
	})
	inClassHead := false
	for i := range toks {
		t := &toks[i]
		if strings.Contains(t.Value, "\n") || t.Value == "{" {
			inClassHead = false
		}
		switch {
		case t.Type == chroma.KeywordType && t.Value == "var":
			t.Type = chroma.Keyword
		case t.Type == chroma.KeywordType:
			t.Type = chroma.NameBuiltin
		case t.Type == chroma.NameNamespace && prevSolid(toks, i) == "namespace":
			t.Type = forced(scTitle)
		case t.Type == chroma.NameClass:
			t.Type, inClassHead = forced(scTitle), true
		case t.Type == chroma.Name && inClassHead:
			t.Type = forced(scTitle)
		}
	}
	return toks
}

var digitsRE = regexp.MustCompile(`^[0-9][0-9_.]*[A-Za-z]*$`)

// refineJava: a method call is not coloured; the class after "new",
// "extends" and "implements" is; a record's components are parameters.
func refineJava(toks []chroma.Token) []chroma.Token {
	head := false
	for i := range toks {
		t := &toks[i]
		prev := prevSolid(toks, i)
		if strings.Contains(t.Value, "\n") || t.Value == "{" || t.Value == "(" {
			head = false
		}
		switch {
		case t.Type == chroma.Name && digitsRE.MatchString(t.Value):
			t.Type = chroma.LiteralNumber
		case t.Type == chroma.NameAttribute:
			t.Type = tokPlain
		case t.Type == chroma.NameClass:
			head = true
			if strings.HasPrefix(nextText(toks, i), "(") {
				t.Type = tokDeclClass
			}
		case t.Type == chroma.Name && (prev == "new" || head && (prev == "implements" || prev == "extends" || prev == ",")):
			t.Type = chroma.NameClass
		case t.Type == chroma.NameFunction && strings.HasPrefix(nextText(toks, i), "("):
			t.Type = tokDeclFunc
		}
	}
	return toks
}

var (
	cTypeWords = hlWords(`const static`)
	cLiterals  = hlWords(`NULL nullptr true false`)
	cBuiltins  = hlWords(`stdin stdout stderr cin cout cerr clog endl`)
	cNoCall    = hlWords(`if for while switch return sizeof decltype catch alignof defined`)
	wordRE     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*`)
)

// refineC: C and C++. A preprocessor line is a meta mark, a keyword and
// a string; "const" and "static" are types; a called function is a
// built-in, a declared one a title with its parameters; the name after
// "struct" is a title; a sign belongs to its number.
func refineC(in []chroma.Token, cpp bool) []chroma.Token {
	toks := make([]chroma.Token, 0, len(in))
	for _, t := range in {
		// "include", "define MAX 16": the directive is a keyword.
		if t.Type == chroma.CommentPreproc && t.Value != "#" {
			lead := len(t.Value) - len(strings.TrimLeft(t.Value, " \t"))
			if w := wordRE.FindString(t.Value[lead:]); w != "" {
				if lead > 0 {
					toks = append(toks, chroma.Token{Type: chroma.CommentPreproc, Value: t.Value[:lead]})
				}
				toks = append(toks, chroma.Token{Type: chroma.Keyword, Value: w})
				if rest := t.Value[lead+len(w):]; rest != "" {
					toks = append(toks, chroma.Token{Type: chroma.CommentPreproc, Value: rest})
				}
				continue
			}
		}
		toks = append(toks, t)
	}
	afterStruct := 0 // 1: the struct's name comes, 2: a declared name may follow
	fnTail := false  // between a declaration's parameter list and its body
	for i := range toks {
		t := &toks[i]
		prev := prevSolid(toks, i)
		v := strings.TrimSpace(t.Value)
		if strings.Contains(t.Value, "\n") || v == "{" || v == ";" {
			fnTail = false
		}
		if v != "" && v != "*" && !(t.Type == chroma.Name && afterStruct > 0) {
			if !(t.Type == chroma.Keyword && (v == "struct" || v == "union" || v == "enum")) {
				afterStruct = 0
			}
		}
		call := strings.HasPrefix(nextText(toks, i), "(")
		switch {
		case t.Type == chroma.CommentPreprocFile:
			t.Type = chroma.LiteralString
		case t.Type == chroma.LiteralStringEscape:
			t.Type = chroma.LiteralString
		case t.Type == chroma.Keyword && (v == "struct" || v == "union" || v == "enum") && !cpp:
			afterStruct = 1
		case t.Type == chroma.Name && afterStruct > 0:
			t.Type = forced(scTitle)
			afterStruct++
			if afterStruct > 2 {
				afterStruct = 0
			}
		case isCode(t.Type) && cLiterals[v]:
			t.Type = chroma.KeywordConstant
		case t.Type == chroma.Keyword && cTypeWords[v]:
			t.Type = chroma.KeywordType
		case t.Type == chroma.Name && v == "size_t":
			t.Type = chroma.KeywordType
		case t.Type == chroma.NameAttribute:
			t.Type = tokPlain
		case t.Type == chroma.Operator && v == "-" && i+1 < len(toks) && toks[i+1].Type.InSubCategory(chroma.LiteralNumber) && (prev == "return" || prev == "(" || prev == "," || prev == "="):
			t.Type = chroma.LiteralNumber
		case (t.Type == chroma.NameFunction || t.Type == chroma.Name) && call && !cNoCall[v]:
			decl := false
			for j := i - 1; j >= 0; j-- {
				if strings.TrimSpace(toks[j].Value) == "" {
					if strings.Contains(toks[j].Value, "\n") {
						break
					}
					continue
				}
				pt, pv := toks[j].Type, strings.TrimSpace(toks[j].Value)
				decl = pt == chroma.KeywordType || pt == chroma.Name || pt == tokPlain || pv == "*" || pv == "&" || pv == ">" || pv == "explicit" || pv == "virtual" || pv == "inline"
				break
			}
			switch {
			case fnTail:
				t.Type = tokPlain
			case decl && cpp:
				t.Type, fnTail = tokDeclTitle, true
			case decl:
				t.Type, fnTail = tokDeclFunc, true
			default:
				t.Type = chroma.NameBuiltin
			}
		case t.Type == chroma.Name && cBuiltins[v] && !cpp:
			t.Type = chroma.NameBuiltin
		case t.Type == chroma.NameFunction:
			t.Type = tokPlain
		}
	}
	return toks
}

var (
	rustTypes    = hlWords(`i8 i16 i32 i64 i128 isize u8 u16 u32 u64 u128 usize f32 f64 str char bool Box Option Result String Vec`)
	rustLiterals = hlWords(`true false Some None Ok Err`)
	rustHeads    = hlWords(`struct enum trait union type`)
)

// refineRust: a name before "(" is a function, a macro a built-in; the
// standard types are types and the standard traits built-ins; "self"
// and "Self" are keywords; a declared type's name is a class, a used
// one is not coloured; a format string is one string.
func refineRust(toks []chroma.Token) []chroma.Token {
	for i := range toks {
		t := &toks[i]
		v := strings.TrimSpace(t.Value)
		prev := prevSolid(toks, i)
		call := strings.HasPrefix(nextText(toks, i), "(")
		switch {
		case t.Type == chroma.LiteralStringDoc:
			t.Type = chroma.CommentSingle
		case t.Type == chroma.LiteralStringInterpol || t.Type == chroma.LiteralStringEscape:
			t.Type = chroma.LiteralString
		case t.Type == chroma.NameFunctionMagic:
			t.Type = chroma.NameBuiltin
		case t.Type == chroma.KeywordPseudo:
			t.Type = tokPlain
		case t.Type == chroma.Keyword && i > 0 && toks[i-1].Type.InSubCategory(chroma.LiteralNumber):
			t.Type = chroma.LiteralNumber // 0u32
		case !isCode(t.Type) || t.Type.InCategory(chroma.Keyword) && v != "self" && v != "Self":
		case v == "self" || v == "Self":
			t.Type = chroma.Keyword
		case t.Type == chroma.NameFunction && prev == "fn":
			t.Type = forced(scTitleFunc)
		case wordRE.FindString(v) != v:
		case rustHeads[prev]:
			t.Type = chroma.NameClass
		case call:
			t.Type = forced(scTitleFunc)
		case rustTypes[v]:
			t.Type = chroma.KeywordType
		case rustLiterals[v]:
			t.Type = chroma.KeywordConstant
		case t.Type == chroma.NameBuiltin:
		default:
			t.Type = tokPlain
		}
	}
	return toks
}
