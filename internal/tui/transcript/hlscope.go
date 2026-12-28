package transcript

import (
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Claude Code highlights code with highlight.js and colours its scopes
// from two tables (2.1.337 bundle, the same live in 2.1.358): an ANSI
// one for the code blocks of an answer (`keyword: blueBright, built_in:
// cyan, type: cyan.dim, literal: blueBright, number: green, string: red,
// "title.function": yellow, "title.class": blueBright, comment: green,
// meta: grey, attr: cyan, name: blueBright, addition: green, deletion:
// red`; title, params, subst, variable and the rest are the text's
// colour) and the syntax theme of the diffs (Monokai Extended, GitHub or
// ANSI; diffcolor.go). sxh lexes with chroma, so the chroma tokens are
// sorted into those scopes here: both tables then apply to the same
// classes.

// hlScope is a syntax class, named after highlight.js's scope.
type hlScope uint8

const (
	scNone       hlScope = iota
	scKeyword            // keyword: if, return, for, import, and, in
	scStorage            // keyword that declares: func, var, const, def, class, type
	scBuiltin            // built_in: len, range, echo
	scType               // type: int, string, error
	scLiteral            // literal: true, nil, None
	scNumber             // number
	scString             // string, regexp
	scTitle              // title: a declared name where the grammar has no kind (Go)
	scTitleFunc          // title.function: a declared (JavaScript: also a called) function
	scTitleClass         // title.class
	scParams             // params: the parameter list of a declaration
	scComment            // comment
	scMeta               // meta: a decorator, a preprocessor line
	scAttr               // attr: a JSON key, an HTML attribute
	scName               // name: an HTML tag's name
	scAddition           // addition: a "+" line of a diff
	scDeletion           // deletion: a "-" line of a diff
	scVarLang            // variable.language: self, this
	scSymbol             // symbol: a Ruby symbol, an HTML entity
	scOperator           // operator
	scAttribute          // attribute: a CSS property
	scSubst              // the text of a string or of an interpolation after a nested class ended (see classify)
	scStringTail
	scTag      // the marks of an HTML tag: grey in an answer, the text's colour in a diff
	scVariable // variable: "$name", "@name", a property, a constant: no colour but in the light diff, and none from a parameter list
	scFuncRest // C++, Go: the text of a parameter list after its first class: a function's colour in an answer
	scDocTag   // the marks and tags of a documentation comment: a comment's colour in an answer, the text's in a diff
)

// storageWords are the keywords Claude Code colours as storage in a diff
// (bundle: `new Set(["const","let","var","function","class","type",
// "interface","enum","namespace","module","def","fn","func","struct",
// "trait","impl"])`).
var storageWords = map[string]bool{
	"const": true, "let": true, "var": true, "function": true, "class": true, "type": true,
	"interface": true, "enum": true, "namespace": true, "module": true, "def": true, "fn": true,
	"func": true, "struct": true, "trait": true, "impl": true,
}

// declWords are the keywords a function's name and parameters follow.
var declWords = map[string]bool{"func": true, "def": true, "function": true, "fn": true, "fun": true}

// scopePiece is a run of one token with one class.
type scopePiece struct {
	text  string
	scope hlScope
}

// scopeClassifier sorts a chroma token stream into scopes. It keeps the
// little state highlight.js's grammars have and chroma's do not: the
// name after a declaring keyword is a title, and the parenthesis group
// after it is the parameter list.
type scopeClassifier struct {
	golang, js, json bool
	yaml             bool
	parenIn          bool // the parentheses belong to the parameter list (Go, Java, C)
	funcRest         bool // C++, Go: see scFuncRest
	listNested       bool // a token with a class came in the parameter list
	decl             bool // a declaring keyword was seen; its name comes next
	wantParams       bool // the next "(" opens the parameter list
	depth            int  // parenthesis depth inside the parameter list
	afterSubst       bool // the last token closed an interpolation
	inSubst          bool // inside an interpolation
	substNested      bool // a token with a class came inside it
}

func newScopeClassifier(lexer string) *scopeClassifier {
	l := strings.ToLower(lexer)
	return &scopeClassifier{
		golang:   l == "go",
		js:       l == "javascript" || l == "typescript" || l == "react" || l == "tsx" || l == "jsx" || l == "typoscript",
		json:     l == "json",
		parenIn:  l == "go" || l == "java" || l == "c" || l == "c++",
		funcRest: l == "c++" || l == "go",
		yaml:     l == "yaml",
	}
}

// newline ends what a line cannot carry over: a declaration whose name
// did not come.
func (c *scopeClassifier) newline() {
	if c.depth == 0 {
		c.decl, c.wantParams = false, false
	}
}

// token returns the pieces of one token with their classes.
func (c *scopeClassifier) token(t chroma.TokenType, v string) []scopePiece {
	sc := c.classify(t, v)
	if v == "\x00" {
		v = "" // a refiner's mark: the end of a one-token interpolation
	}
	// Claude Code's renderer of an answer's code block draws the rest of
	// a scope, after a nested scope ended, in the colour of the scope
	// around it (2.1.358, live): the text of a string after an
	// interpolation is not red, and an interpolation's closing brace
	// after a literal is. A diff's renderer does not do this.
	switch {
	case t == tokInterpVar:
		c.inSubst, c.afterSubst, c.substNested = true, false, false
	case t == chroma.LiteralStringInterpol:
		opening := !c.inSubst
		if !opening && c.substNested {
			sc = scSubst
		}
		c.inSubst, c.afterSubst = opening, !opening
		if opening {
			c.substNested = false
		}
	case sc == scString && c.afterSubst:
		sc = scStringTail // and what follows of the string
	case strings.TrimSpace(v) != "":
		c.afterSubst = false
		if c.inSubst && sc != scNone && sc != scVariable {
			c.substNested = true
		}
	}
	if c.depth == 0 && !c.wantParams {
		if sc == scNone && c.decl && strings.TrimSpace(v) != "" && !strings.HasPrefix(strings.TrimSpace(v), "(") {
			c.decl = false // something else than a name or a list followed
		}
		if !(sc == scNone && c.decl && strings.Contains(v, "(")) {
			return []scopePiece{{v, sc}}
		}
		c.wantParams = true // "function (a, b)": a list with no name
	}
	if sc != scNone && sc != scVarLang {
		c.listNested = c.depth > 0
		return []scopePiece{{v, sc}} // a type, a string or a number in the list keeps its class
	}
	// Walk the text for the parentheses of the parameter list. Go's
	// grammar puts them in the list, the others leave them out.
	var out []scopePiece
	add := func(s string, sc hlScope) {
		if s == "" {
			return
		}
		if n := len(out); n > 0 && out[n-1].scope == sc {
			out[n-1].text += s
			return
		}
		out = append(out, scopePiece{s, sc})
	}
	for _, r := range v {
		ch := string(r)
		switch {
		case r == '(' && c.depth == 0:
			if !c.wantParams {
				add(ch, scNone)
				continue
			}
			c.depth, c.wantParams, c.decl, c.listNested = 1, false, false, false
			if c.parenIn {
				add(ch, scParams)
			} else {
				add(ch, scNone)
			}
		case c.depth == 0:
			if c.wantParams && r != ' ' && r != '\t' {
				c.wantParams, c.decl = false, false // no list came
			}
			add(ch, scNone)
		case r == '(':
			c.depth++
			add(ch, scParams)
		case r == ')':
			c.depth--
			if c.depth == 0 && !c.parenIn {
				add(ch, scNone)
			} else {
				add(ch, scParams)
			}
		default:
			add(ch, scParams)
		}
	}
	if c.funcRest && c.listNested {
		for i := range out {
			if out[i].scope == scParams {
				out[i].scope = scFuncRest
			}
		}
	}
	return out
}

// classify is the class of a token by its chroma type.
func (c *scopeClassifier) classify(t chroma.TokenType, v string) hlScope {
	switch {
	case t == tokPlain:
		return scNone
	case t == tokDeclFunc:
		c.decl, c.wantParams = false, true
		return scTitleFunc
	case t == tokInterpVar:
		return scVariable
	case t == tokDeclTitle:
		c.decl, c.wantParams = false, true
		return scTitle
	case t == tokDeclClass:
		c.decl, c.wantParams = false, true
		return scTitleClass
	case t <= tokForced:
		if sc := hlScope(tokForced - t); sc == scTitleFunc || sc == scTitle || sc == scTitleClass {
			c.decl = false // the declared name came, with no parameter list to colour
			return sc
		}
		return hlScope(tokForced - t)
	case t == chroma.CommentPreproc, t == chroma.CommentPreprocFile, t == chroma.NameDecorator:
		return scMeta
	case t.InCategory(chroma.Comment):
		return scComment
	case t == chroma.KeywordConstant:
		return scLiteral
	case t == chroma.KeywordType:
		return scType
	case t.InCategory(chroma.Keyword):
		w := strings.TrimSpace(v)
		if declWords[w] {
			c.decl = true
			c.wantParams = c.golang // Go: "func(" and "func (r T)" open the list at once
		}
		if storageWords[w] {
			return scStorage
		}
		return scKeyword
	case t == chroma.OperatorWord:
		return scKeyword
	case t == chroma.NameBuiltinPseudo:
		return scVarLang
	case t.InSubCategory(chroma.NameBuiltin):
		return scBuiltin
	case t == chroma.NameFunctionMagic, t.InSubCategory(chroma.NameFunction):
		switch {
		case c.decl && c.golang:
			c.decl, c.wantParams = false, true
			return scTitle
		case c.decl:
			c.decl, c.wantParams = false, true
			return scTitleFunc
		case c.js:
			return scTitleFunc
		}
		return scNone
	case t == chroma.NameClass:
		return scTitleClass
	case t == chroma.NameTag:
		if c.json || c.yaml {
			return scAttr
		}
		return scName
	case t == chroma.NameAttribute:
		return scAttr
	case t == chroma.LiteralStringInterpol, t == chroma.LiteralStringEscape:
		return scNone
	case t.InSubCategory(chroma.LiteralString):
		return scString
	case t.InSubCategory(chroma.LiteralNumber):
		return scNumber
	case t == chroma.GenericInserted:
		return scAddition
	case t == chroma.GenericDeleted:
		return scDeletion
	}
	return scNone
}

// scopeSpec is a class's colour in an answer's code block (Claude Code's
// ANSI table, through the theme's Code* tokens).
func scopeSpec(sc hlScope, th *theme.Theme) theme.Spec {
	switch sc {
	case scKeyword, scStorage, scLiteral, scTitleClass, scName:
		return th.Spec(theme.CodeKeyword)
	case scBuiltin, scAttr:
		return th.Spec(theme.CodeBuiltin)
	case scType:
		return th.Spec(theme.CodeBuiltin).Merge(theme.Spec{Faint: true})
	case scNumber:
		return th.Spec(theme.CodeNumber)
	case scString:
		return th.Spec(theme.CodeString)
	case scTitleFunc, scFuncRest:
		return th.Spec(theme.CodeFunction)
	case scComment, scDocTag:
		return th.Spec(theme.CodeComment)
	case scMeta, scTag:
		if th.NoColor {
			return theme.Spec{}
		}
		return theme.Spec{FG: ansi.BrightBlack}
	case scSubst:
		return th.Spec(theme.CodeString)
	case scAddition:
		return th.Spec(theme.CodeNumber) // green
	case scDeletion:
		return th.Spec(theme.CodeString) // red
	}
	return theme.Spec{}
}
