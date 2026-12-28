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
	// tokInterpVar is a variable in a string: it opens an interpolation
	// (the mark "\x00" closes it) and has the variables' class.
	tokInterpVar chroma.TokenType = -19004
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
	"ruby":       refineRuby,
	"php":        refinePHP,
	"bash":       refineShell,
	"sql":        refineSQL,
	"mysql":      refineSQL,
	"json":       refineJSON,
	"yaml":       refineYAML,
	"css":        refineCSS,
	"html":       refineHTML,
	"c":          func(t []chroma.Token) []chroma.Token { return refineC(t, false) },
	"c++":        func(t []chroma.Token) []chroma.Token { return refineC(t, true) },
}

func refineTokens(lexer string, toks []chroma.Token) []chroma.Token {
	f := refiners[strings.ToLower(lexer)]
	if f == nil {
		return toks
	}
	n := 0
	for _, t := range toks {
		if t.Value != "" { // some lexers give empty tokens
			toks[n] = t
			n++
		}
	}
	return f(toks[:n])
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

// prevIndex is the index of the last non-blank token before i (-1:
// none).
func prevIndex(toks []chroma.Token, i int) int {
	for j := i - 1; j >= 0; j-- {
		if strings.TrimSpace(toks[j].Value) != "" {
			return j
		}
	}
	return -1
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
	identRE     = regexp.MustCompile(`[A-Za-z_$][A-Za-z0-9_$]*`)
	identTailRE = regexp.MustCompile(`^[A-Za-z0-9_$]+$`)
	// highlight.js's CLASS_REFERENCE: Float32Array, CSSFactory, FPs and
	// JSON; a single letter or an upper-case constant is not one.
	jsClassRE = regexp.MustCompile(`^(JSON|[A-Z][a-z]+([A-Z][a-z]*|\d)*|[A-Z]{2,}([A-Z][a-z]+|\d)+([A-Z][a-z]*)*|[A-Z]{2,}[a-z]+([A-Z][a-z]+|\d)*([A-Z][a-z]*)*)$`)

	jsConstRE = regexp.MustCompile(`^[A-Z][A-Z_0-9]+$`)

	jsKeywords = hlWords(`as in of if for while finally var new function do return void else break catch instanceof with throw
		case default try switch continue typeof delete let yield const class debugger async await static import from export
		extends get set using`)
	tsKeywords = hlWords(`type interface public private protected implements declare abstract readonly enum override satisfies
		namespace module keyof is infer asserts accessor`)
	jsLiterals = hlWords(`true false null undefined NaN Infinity`)
	tsTypes    = hlWords(`any void number boolean string object never symbol bigint unknown`)
	jsVarLang  = hlWords(`this super arguments console window document localStorage sessionStorage module global`)
)

// refineJS: JavaScript and TypeScript as highlight.js's grammar colours
// them. A word after a dot is a property, never a keyword; a name right
// before "(" is a function; a name right before ":" is an attr (an
// object key, a typed member or parameter); a capitalised name is a
// class.
func refineJS(in []chroma.Token, ts bool) []chroma.Token {
	// The lexer gives "MAX_RETRIES" as two names.
	joined := make([]chroma.Token, 0, len(in))
	for _, t := range in {
		if n := len(joined); n > 0 && t.Type == chroma.NameOther && joined[n-1].Type == chroma.NameOther &&
			identTailRE.MatchString(t.Value) && identRE.FindString(joined[n-1].Value) == joined[n-1].Value {
			joined[n-1].Value += t.Value
			continue
		}
		joined = append(joined, t)
	}
	toks := splitTokens(joined, identRE)
	subst := false // inside a template's ${ }
	for i := range toks {
		t := &toks[i]
		if t.Type == chroma.LiteralStringInterpol {
			subst = t.Value != "}"
		}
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
			t.Type = forced(scTitleFunc)
		case jsConstRE.MatchString(w), afterDot && !subst:
			t.Type = forced(scVariable) // a constant, a property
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
		// "int MAX =", "String name =": a type, a variable and an operator
		// (a generic type does not make the pattern).
		if (t.Type == chroma.Name || t.Type == chroma.KeywordType) && i+4 < len(toks) && toks[i+1].Type == chroma.TextWhitespace &&
			toks[i+2].Type == chroma.Name && toks[i+3].Type == chroma.TextWhitespace && toks[i+4].Value == "=" &&
			(i+5 >= len(toks) || toks[i+5].Value != "=") && !digitsRE.MatchString(t.Value) {
			t.Type, toks[i+2].Type, toks[i+4].Type = chroma.KeywordType, forced(scVariable), forced(scOperator)
			continue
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
		case t.Type == chroma.Name && (prev == "let" || prev == "mut" && i >= 2 && prevSolid(toks, prevIndex(toks, i)) == "let"):
			t.Type = forced(scVariable)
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

var (
	rubyKeywords = hlWords(`alias and begin BEGIN break case class defined do else elsif end END ensure for if in module next not or
		redo require rescue retry return self super then undef unless until when while yield include extend prepend public private
		protected raise throw def`)
	rubyBuiltins = hlWords(`proc lambda attr_accessor attr_reader attr_writer define_method private_constant module_function`)
	rubyLiterals = hlWords(`true false nil`)
	rubyClassRE  = regexp.MustCompile(`^([A-Z]+[a-z0-9]+)+$`)
)

// refineRuby: the keywords, built-ins and literals are highlight.js's
// lists, whatever the lexer calls them; a CamelCase constant is a
// class, with the "::" of its path; a symbol has a class of its own; a
// block's parameters are parameters.
func refineRuby(in []chroma.Token) []chroma.Token {
	// "nil?" and "1.5" come in pieces or as one name.
	toks := make([]chroma.Token, 0, len(in))
	for i := 0; i < len(in); i++ {
		t := in[i]
		switch {
		case t.Type == chroma.Name && (t.Value == "nil?" || t.Value == "true?" || t.Value == "false?"):
			toks = append(toks, chroma.Token{Type: forced(scLiteral), Value: t.Value[:len(t.Value)-1]}, chroma.Token{Type: tokPlain, Value: "?"})
		case t.Type.InSubCategory(chroma.LiteralNumber) && i+2 < len(in) && in[i+1].Value == "." && in[i+2].Type.InSubCategory(chroma.LiteralNumber):
			toks = append(toks, chroma.Token{Type: chroma.LiteralNumberFloat, Value: t.Value + "." + in[i+2].Value})
			i += 2
		default:
			toks = append(toks, t)
		}
	}
	bars := 0
	for i := range toks {
		t := &toks[i]
		v := strings.TrimSpace(t.Value)
		if strings.Contains(t.Value, "\n") {
			bars = 0
		}
		if t.Type == chroma.Operator && v == "|" {
			if p := prevSolid(toks, i); bars == 0 && (p == "do" || p == "{") {
				bars = 1
			} else if bars == 1 {
				bars = 2
			}
			continue
		}
		afterDot := prevSolid(toks, i) == "." || prevSolid(toks, i) == "&."
		switch {
		case t.Type == chroma.LiteralStringSymbol:
			// "key:" takes its colon with it.
			if i+1 < len(toks) && toks[i+1].Value == ":" && !strings.HasPrefix(v, ":") {
				toks[i+1].Type = forced(scSymbol)
			}
			t.Type = forced(scSymbol)
		case t.Type == chroma.Operator && v == "::" && i > 0 && i+1 < len(toks) && rubyClassRE.MatchString(toks[i-1].Value) && rubyClassRE.MatchString(toks[i+1].Value):
			t.Type = chroma.NameClass
		case t.Type == chroma.NameVariableInstance || t.Type == chroma.NameVariableGlobal || t.Type == chroma.NameVariableClass:
			t.Type = forced(scVariable)
		case t.Type == chroma.NameConstant && jsConstRE.MatchString(v) && strings.HasPrefix(nextSolid(toks, i), "=") && !strings.HasPrefix(nextSolid(toks, i), "=="):
			t.Type = forced(scVariable) // a constant's declaration
		case !isCode(t.Type) || t.Type == chroma.NameFunction:
		case wordRE.FindString(v) != v:
		case bars == 1:
			t.Type = forced(scParams)
		case afterDot:
			t.Type = tokPlain
		case rubyLiterals[v]:
			t.Type = chroma.KeywordConstant
		case rubyKeywords[v]:
			t.Type = chroma.Keyword
		case rubyBuiltins[v]:
			t.Type = chroma.NameBuiltin
		case rubyClassRE.MatchString(v):
			t.Type = chroma.NameClass
		default:
			t.Type = tokPlain
		}
	}
	return toks
}

var (
	phpLiterals = hlWords(`null true false NULL TRUE FALSE`)
	phpTypes    = hlWords(`int float string bool void mixed never object iterable callable`)
	phpNameRE   = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)
)

// refinePHP: "<?php" is a meta mark; the segments of a namespace are
// classes and those of an import titles; a declared class or function
// and a return type are titles; a variable has no colour, in a
// parameter list too; "self" is a built-in.
func refinePHP(in []chroma.Token) []chroma.Token {
	toks := make([]chroma.Token, 0, len(in))
	for i := 0; i < len(in); i++ {
		t := in[i]
		if t.Value == "<" && i+2 < len(in) && in[i+1].Value == "?" && in[i+2].Value == "php" {
			toks = append(toks, chroma.Token{Type: chroma.CommentPreproc, Value: "<?php"})
			i += 2
			continue
		}
		toks = append(toks, t)
	}
	segments := func(t chroma.Token, typ chroma.TokenType) []chroma.Token {
		var out []chroma.Token
		pos := 0
		for _, m := range phpNameRE.FindAllStringIndex(t.Value, -1) {
			if m[0] > pos {
				out = append(out, chroma.Token{Type: tokPlain, Value: t.Value[pos:m[0]]})
			}
			out = append(out, chroma.Token{Type: typ, Value: t.Value[m[0]:m[1]]})
			pos = m[1]
		}
		if pos < len(t.Value) {
			out = append(out, chroma.Token{Type: tokPlain, Value: t.Value[pos:]})
		}
		return out
	}
	out := make([]chroma.Token, 0, len(toks))
	subst := false // inside a string's { }
	for i, t := range toks {
		v := strings.TrimSpace(t.Value)
		prev := prevSolid(toks, i)
		switch {
		case t.Type == chroma.LiteralStringInterpol:
			subst = v != "}"
		case t.Type == chroma.LiteralStringDoc:
			t.Type = chroma.CommentMultiline
		case t.Type == chroma.NameVariable && subst:
			t.Type = tokPlain
		case t.Type == chroma.NameVariable:
			t.Type = forced(scVariable)
		case (t.Type == chroma.NameAttribute || t.Type == chroma.NameConstant) && (prev == "const" || prev == "::") && jsConstRE.MatchString(v):
			t.Type = forced(scVariable) // a class constant
		case t.Type == chroma.NameAttribute || t.Type == chroma.NameConstant:
			t.Type = tokPlain
		case t.Type == chroma.NameClass:
			t.Type = forced(scTitle)
		case (t.Type == chroma.NameFunction || t.Type == chroma.NameFunctionMagic) && prev == "function":
			t.Type = tokDeclTitle
		case t.Type == chroma.Keyword && phpLiterals[v]:
			t.Type = chroma.KeywordConstant
		case t.Type == chroma.NameOther && prev == "namespace":
			out = append(out, segments(t, chroma.NameClass)...)
			continue
		case t.Type == chroma.NameOther && prev == "use":
			out = append(out, segments(t, forced(scTitle))...)
			continue
		case t.Type == chroma.NameOther && prev == "new":
			t.Type = chroma.NameClass
		case t.Type == chroma.NameOther && phpTypes[v]:
			t.Type = chroma.Keyword
		case t.Type == chroma.NameOther && (v == "self" || v == "static" || v == "parent"):
			t.Type = chroma.NameBuiltin
		case t.Type == chroma.NameOther && (prev == "?" || prev == ":") && rubyClassRE.MatchString(v):
			t.Type = forced(scTitle) // a return type
		case t.Type == chroma.NameOther || t.Type == chroma.NameFunction:
			t.Type = tokPlain
		}
		out = append(out, t)
	}
	return out
}

var (
	shKeywords = hlWords(`if then else elif fi time for while until in do done case esac coproc function select`)
	shLiterals = hlWords(`true false`)
	// highlight.js's bash built-ins: the shell's, bash's and zsh's own
	// commands and the GNU core utilities.
	shBuiltins = hlWords(`break cd continue eval exec exit export getopts hash pwd readonly return shift test times trap umask unset
		alias bind builtin caller command declare echo enable help let local logout mapfile printf read readarray source sudo type
		typeset ulimit unalias set shopt
		autoload bg bindkey bye cap chdir clone comparguments compcall compctl compdescribe compfiles compgroups compquote comptags
		comptry compvalues dirs disable disown echotc echoti emulate fc fg float functions getcap getln history integer jobs kill
		limit log noglob popd print pushd pushln rehash sched setcap setopt stat suspend ttyctl unfunction unhash unlimit unsetopt
		vared wait whence where which zcompile zformat zftp zle zmodload zparseopts zprof zpty zregexparse zsocket zstyle ztcp
		arch base64 basename cat chcon chgrp chmod chown chroot cksum comm cp csplit cut date dd df dir dircolors dirname du env
		expand expr factor fmt fold groups head hostid id install join link ln logname ls md5sum mkdir mkfifo mknod mktemp mv nice
		nl nohup nproc numfmt od paste pathchk pinky pr printenv ptx readlink realpath rm rmdir runcon seq sha1sum sha224sum
		sha256sum sha384sum sha512sum shred shuf sleep sort split stdbuf stty sum sync tac tail tee timeout touch tr truncate
		tsort tty uname unexpand uniq unlink users vdir wc who whoami yes`)
	shWordRE = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9._-]*`)
)

// refineShell: highlight.js's bash grammar looks words up in its lists
// wherever they stand ("dir=" is the dir command to it); a variable in a
// string is an interpolation; a number counts only in $(( )); the name
// before "()" is a title.
func refineShell(toks []chroma.Token) []chroma.Token {
	out := make([]chroma.Token, 0, len(toks))
	arith := false
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		v := strings.TrimSpace(t.Value)
		isStr := func(j int) bool { return j >= 0 && j < len(toks) && toks[j].Type.InSubCategory(chroma.LiteralString) }
		switch {
		case t.Type == chroma.LiteralStringInterpol && v != "}":
			// "${name:-word}" is one variable.
			j := i + 1
			for ; j < len(toks) && !(toks[j].Type == chroma.LiteralStringInterpol && strings.TrimSpace(toks[j].Value) == "}") && !strings.Contains(toks[j].Value, "\n"); j++ {
				t.Value += toks[j].Value
			}
			if j < len(toks) && toks[j].Type == chroma.LiteralStringInterpol {
				t.Value += toks[j].Value
				i = j
			} else {
				i = j - 1
			}
			out = append(out, chroma.Token{Type: tokInterpVar, Value: t.Value}, chroma.Token{Type: chroma.LiteralStringInterpol, Value: "\x00"})
			continue
		case t.Type == chroma.Keyword && v == "$((":
			arith, t.Type = true, tokPlain
		case t.Type == chroma.Keyword && v == "))":
			arith, t.Type = false, tokPlain
		case t.Type.InSubCategory(chroma.LiteralNumber):
			if !arith {
				t.Type = tokPlain
			}
		case t.Type == chroma.NameVariable && strings.HasPrefix(v, "$"):
			if isStr(i-1) || isStr(i+1) {
				out = append(out, chroma.Token{Type: tokInterpVar, Value: t.Value}, chroma.Token{Type: chroma.LiteralStringInterpol, Value: "\x00"})
				continue
			}
			t.Type = forced(scVariable)
		case t.Type == chroma.Text || t.Type == chroma.NameBuiltin || t.Type == chroma.NameVariable || t.Type.InCategory(chroma.Keyword):
			if strings.TrimSpace(nextText(toks, i)) == "(" && i+2 < len(toks) && strings.HasPrefix(toks[i+2].Value, ")") && shWordRE.FindString(v) == v {
				t.Type = forced(scTitle)
				break
			}
			pos := 0
			for _, m := range shWordRE.FindAllStringIndex(t.Value, -1) {
				w := t.Value[m[0]:m[1]]
				var typ chroma.TokenType
				switch {
				case m[0] > 0 && (t.Value[m[0]-1] == '-' || t.Value[m[0]-1] == '/' || t.Value[m[0]-1] == '.'):
					continue // an option, a path
				case shKeywords[w]:
					typ = chroma.Keyword
				case shBuiltins[w]:
					typ = chroma.NameBuiltin
				case shLiterals[w]:
					typ = chroma.KeywordConstant
				default:
					continue
				}
				if m[0] > pos {
					out = append(out, chroma.Token{Type: tokPlain, Value: t.Value[pos:m[0]]})
				}
				out = append(out, chroma.Token{Type: typ, Value: w})
				pos = m[1]
			}
			if pos == len(t.Value) {
				continue
			}
			t = chroma.Token{Type: tokPlain, Value: t.Value[pos:]}
		}
		out = append(out, t)
	}
	return out
}

// highlight.js's SQL lists: the reserved words of the standard (less the
// functions, which count only before a parenthesis), its types, its
// literals, and the words that are keywords only in a pair.
var (
	sqlKeywords = hlWords(`all allocate alter and any are array as asensitive asymmetric at atomic authorization begin begin_frame
		begin_partition between both by call called cardinality cascaded case char_length character_length check classifier close
		collate collect column commit condition connect constraint contains convert copy corresponding create cross cube current
		current_row cursor cycle day deallocate declare default define delete describe deterministic disconnect distinct double drop
		dynamic each else empty end end_frame end_partition equals escape every except exec execute exists external false fetch
		filter for foreign frame_row free from full function fusion get global grant group grouping groups having hold hour
		identity in indicator initial inner inout insensitive insert intersect intersection into is join language large lateral
		leading left like like_regex local match match_number match_recognize matches member merge method minute modifies module
		month multiset natural new no none normalize not null octet_length occurrences_regex of offset old omit on one only open
		or order out outer over overlaps overlay parameter partition pattern per percent period portion precedes precision prepare
		primary procedure ptf range reads recursive ref references referencing release result return returns revoke right rollback
		rollup rows running savepoint scope scroll search second seek select sensitive set show similar skip some specific
		specifictype sql sqlexception sqlstate sqlwarning start static submultiset subset succeeds symmetric system table
		tablesample then timezone_hour timezone_minute to trailing translation trigger true truncate uescape union unique unknown
		update user using value values versioning when whenever where window with within without year
		add asc collation desc final first last view`)
	sqlTypes = hlWords(`bigint binary blob boolean char character clob date dec decfloat decimal float int integer interval nchar
		nclob national numeric real row smallint time timestamp varchar varying varbinary`)
	sqlFunctions = hlWords(`abs acos array_agg asin atan avg cast ceil ceiling coalesce corr cos cosh count covar_pop covar_samp
		cume_dist dense_rank deref element exp extract first_value floor json_array json_arrayagg json_exists json_object
		json_objectagg json_query json_table json_table_primitive json_value lag last_value lead listagg ln log log10 lower max
		min mod nth_value ntile nullif percent_rank percentile_cont percentile_disc position position_regex power rank regr_avgx
		regr_avgy regr_count regr_intercept regr_r2 regr_slope regr_sxx regr_sxy regr_syy row_number sin sinh sqrt stddev_pop
		stddev_samp substring substring_regex sum tan tanh translate translate_regex treat trim trim_array unnest upper value_of
		var_pop var_samp width_bucket`)
	sqlBare = hlWords(`current_catalog current_date current_default_transform_group current_path current_role current_schema
		current_transform_group_for_type current_user session_user system_time system_user current_time localtime
		current_timestamp localtimestamp`)
	sqlLiterals = hlWords(`true false unknown`)
	sqlPairs    = map[string]string{"key": "primary foreign", "sets": "grouping", "overflow": "on", "nulls": "respect ignore"}
)

// refineSQL sorts every word by highlight.js's lists, whatever the lexer
// (SQL, MySQL) calls it: "IF" and "LIMIT" are no keywords there, a
// function counts before "(" only, an operator has a class of its own.
func refineSQL(in []chroma.Token) []chroma.Token {
	toks := make([]chroma.Token, 0, len(in))
	for i := 0; i < len(in); i++ {
		t := in[i]
		if t.Type.InSubCategory(chroma.LiteralNumber) && i+2 < len(in) && in[i+1].Value == "." && in[i+2].Type.InSubCategory(chroma.LiteralNumber) {
			toks = append(toks, chroma.Token{Type: chroma.LiteralNumberFloat, Value: t.Value + "." + in[i+2].Value})
			i += 2
			continue
		}
		toks = append(toks, t)
	}
	for i := range toks {
		t := &toks[i]
		v := strings.TrimSpace(t.Value)
		if !isCode(t.Type) || v == "" {
			continue
		}
		if t.Type == chroma.Operator {
			// ">=" may come as two tokens.
			t.Type = forced(scOperator)
			continue
		}
		if wordRE.FindString(v) != v {
			continue
		}
		w := strings.ToLower(v)
		prev := strings.ToLower(prevSolid(toks, i))
		switch {
		case prevSolid(toks, i) == ".":
			t.Type = tokPlain
		case sqlFunctions[w]:
			if strings.HasPrefix(strings.TrimSpace(nextText(toks, i)), "(") {
				t.Type = chroma.NameBuiltin
			} else {
				t.Type = tokPlain
			}
		case sqlBare[w]:
			t.Type = chroma.NameBuiltin
		case sqlTypes[w]:
			t.Type = chroma.KeywordType
		case sqlLiterals[w]:
			t.Type = chroma.KeywordConstant
		case sqlKeywords[w]:
			t.Type = chroma.Keyword
		case sqlPairs[w] != "" && hlWords(sqlPairs[w])[prev]:
			t.Type = chroma.Keyword
		default:
			t.Type = tokPlain
		}
	}
	return toks
}

// refineJSON: a string before a colon is a key, alone on its line too;
// true, false and null are keywords.
func refineJSON(toks []chroma.Token) []chroma.Token {
	for i := range toks {
		t := &toks[i]
		switch {
		case t.Type == chroma.KeywordConstant:
			t.Type = chroma.Keyword
		case t.Type.InSubCategory(chroma.LiteralString) && strings.HasPrefix(nextSolid(toks, i), ":"):
			t.Type = chroma.NameTag
		}
	}
	return toks
}

// refineYAML: a key takes its colon; a plain scalar, a block scalar and
// its mark are strings.
func refineYAML(in []chroma.Token) []chroma.Token {
	toks := make([]chroma.Token, 0, len(in))
	for i, t := range in {
		switch {
		case t.Type == chroma.Punctuation && strings.HasPrefix(t.Value, ":") && i > 0 && in[i-1].Type == chroma.NameTag:
			toks = append(toks, chroma.Token{Type: chroma.NameTag, Value: ":"})
			if rest := t.Value[1:]; rest != "" {
				toks = append(toks, chroma.Token{Type: chroma.Text, Value: rest})
			}
			continue
		case t.Type == chroma.Punctuation && (strings.TrimSpace(t.Value) == ">" || strings.TrimSpace(t.Value) == "|") && strings.HasPrefix(prevSolid(in, i), ":"):
			t.Type = chroma.LiteralString
		case t.Type == chroma.LiteralStringDoc:
			t.Type = chroma.LiteralString
		case t.Type == chroma.Literal:
			// "db]": the flow brackets and commas are not the scalar's.
			v := t.Value
			cut := strings.TrimRight(v, "]},")
			if cut != "" {
				toks = append(toks, chroma.Token{Type: chroma.LiteralString, Value: cut})
			}
			if cut != v {
				toks = append(toks, chroma.Token{Type: chroma.Punctuation, Value: v[len(cut):]})
			}
			continue
		}
		toks = append(toks, t)
	}
	return toks
}

var (
	cssTokenRE = regexp.MustCompile("(?s)" + strings.Join([]string{
		`(/\*.*?(?:\*/|$))`,                                       // 1 comment
		`("(?:[^"\\\n]|\\.)*"?|'(?:[^'\\\n]|\\.)*'?)`,             // 2 string
		`(@[A-Za-z-]+)`,                                           // 3 at-rule
		`(![ \t]*important)`,                                      // 4 meta
		`(#(?:[0-9a-fA-F]{8}|[0-9a-fA-F]{6}|[0-9a-fA-F]{3,4})\b)`, // 5 colour
		`((?:\b\d+(?:\.\d+)?|\.\d+)(?:%|em|ex|ch|rem|vw|vh|vmin|vmax|cm|mm|in|pt|pc|px|deg|grad|rad|turn|ms|s|Hz|kHz|dpi|dpcm|dppx)?)`, // 6 number
		`(--[A-Za-z0-9_-]+|-?[A-Za-z_][A-Za-z0-9_-]*)`, // 7 word
	}, "|"))
	cssValueStart = regexp.MustCompile(`^:(?:[ \t]|["'#.\d-]|$)`)
)

// refineCSS reads the text again, as highlight.js's grammar colours it:
// selectors have no class; a property is an attribute and a custom
// property an attr; in a value a function is a built-in; a number takes
// its unit ("fr" is none); an at-rule is a keyword. It does not need the
// braces around a declaration, so a line of a diff reads the same.
func refineCSS(in []chroma.Token) []chroma.Token {
	var b strings.Builder
	for _, t := range in {
		b.WriteString(t.Value)
	}
	return lexCSS(b.String())
}

func lexCSS(text string) []chroma.Token {
	var out []chroma.Token
	pos := 0
	value, at := false, false
	plain := func(s string) {
		for _, r := range s {
			switch r {
			case ';', '{', '}', '\n':
				value = false
				if r != '\n' {
					at = false
				}
			}
		}
		if s != "" {
			out = append(out, chroma.Token{Type: tokPlain, Value: s})
		}
	}
	for _, m := range cssTokenRE.FindAllStringSubmatchIndex(text, -1) {
		plain(text[pos:m[0]])
		pos = m[1]
		v := text[m[0]:m[1]]
		rest := text[m[1]:]
		typ := tokPlain
		switch {
		case m[2] >= 0:
			typ = chroma.CommentMultiline
		case m[4] >= 0:
			typ = chroma.LiteralString
		case m[6] >= 0:
			typ, at = chroma.Keyword, true
		case m[8] >= 0:
			typ = chroma.CommentPreproc
		case m[10] >= 0, m[12] >= 0:
			typ = chroma.LiteralNumber
		case cssValueStart.MatchString(rest) && !value:
			if strings.HasPrefix(v, "--") {
				typ = chroma.NameAttribute
			} else {
				typ = forced(scAttribute)
			}
			value = true
		case value && !at && strings.HasPrefix(rest, "("):
			typ = chroma.NameBuiltin
		}
		out = append(out, chroma.Token{Type: typ, Value: v})
	}
	plain(text[pos:])
	return out
}

// refineHTML: the marks of a tag have a class of their own; DOCTYPE's
// name is a keyword; an entity is a symbol; a style and a script element
// are read as CSS and JavaScript.
func refineHTML(in []chroma.Token) []chroma.Token {
	out := make([]chroma.Token, 0, len(in))
	region := "" // "style" or "script": inside that element
	var held []chroma.Token
	flush := func() {
		switch {
		case len(held) == 0:
		case region == "style":
			out = append(out, refineCSS(held)...)
		default:
			out = append(out, refineJS(held, false)...)
		}
		held = nil
	}
	for i := 0; i < len(in); i++ {
		t := in[i]
		closing := t.Value == "<" && i+2 < len(in) && in[i+1].Value == "/" && in[i+2].Value == region
		if region != "" && !closing {
			held = append(held, t)
			continue
		}
		if closing {
			flush()
			region = ""
		}
		switch {
		case t.Type == chroma.CommentPreproc && strings.HasPrefix(strings.ToUpper(t.Value), "<!DOCTYPE "):
			body := strings.TrimSuffix(t.Value[10:], ">")
			out = append(out, chroma.Token{Type: chroma.CommentPreproc, Value: t.Value[:10]}, chroma.Token{Type: chroma.Keyword, Value: body})
			if strings.HasSuffix(t.Value, ">") {
				out = append(out, chroma.Token{Type: chroma.CommentPreproc, Value: ">"})
			}
			continue
		case t.Type == chroma.Punctuation && (t.Value == "<" || t.Value == ">" || t.Value == "/" || t.Value == "/>" || t.Value == "</"):
			if t.Value == ">" {
				// The element that opened: "<style ...>".
				for j := i - 1; j >= 0 && in[j].Value != "<"; j-- {
					if in[j].Type == chroma.NameTag && j > 0 && in[j-1].Value == "<" && (in[j].Value == "style" || in[j].Value == "script") {
						region = in[j].Value
					}
				}
			}
			t.Type = forced(scTag)
		case t.Type == chroma.Operator && t.Value == "=" && i > 0 && in[i-1].Type == chroma.NameAttribute:
			t.Type = forced(scTag)
		case t.Type == chroma.NameEntity:
			t.Type = forced(scSymbol)
		}
		out = append(out, t)
	}
	flush()
	return out
}
