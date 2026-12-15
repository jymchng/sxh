package repl

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/dop251/goja/ast"
	"github.com/dop251/goja/file"
	"github.com/dop251/goja/parser"

	"github.com/sxh-io/sxh/internal/codemode"
)

// A script is run as the body of an async function, so that top-level
// await and return work (goja has no top-level await): its top-level
// declarations become globals of the realm (they stay defined for later
// calls), function declarations are hoisted, and a last expression
// statement is returned as the result.

const wrapHead = "(async function __replMain() {\n"
const wrapTail = "\n})"

// staticError is a script refused before anything in it ran.
type staticError struct {
	msg   string
	label string
}

func (e *staticError) Error() string { return e.msg }

// program is a rewritten script.
type program struct {
	src      string   // the function expression to evaluate
	declared []string // top-level names it declares (sorted)
	lexical  []string // the let/const/class names among them
}

var (
	reservedRE = regexp.MustCompile(`\b__repl[A-Za-z0-9_$]*`)
	importRE   = regexp.MustCompile(`(?m)^\s*import\s*(?:[\w*{]|["'])`)
	requireRE  = regexp.MustCompile(`(?:^|[^.\w$])require\s*\(`)
	dynImpRE   = regexp.MustCompile(`(?:^|[^.\w$])import\s*\(`)
	withRE     = regexp.MustCompile(`(?:^|[^.\w$])with\s*\(`)
)

// stripLiterals blanks the strings, template text and comments of code
// (same length), for the scans that must not see them.
func stripLiterals(code string) string {
	b := []byte(code)
	n := len(b)
	i := 0
	var tmplDepth []int // brace depth at each open ${ of a template
	depth := 0
	blank := func(from, to int) {
		for k := from; k < to && k < n; k++ {
			if b[k] != '\n' {
				b[k] = ' '
			}
		}
	}
	inTemplate := func(start int) int {
		// from start (after ` or }) to the closing ` or ${; returns the index after.
		k := start
		for k < n {
			switch b[k] {
			case '\\':
				k += 2
				continue
			case '`':
				blank(start, k)
				return k + 1
			case '$':
				if k+1 < n && b[k+1] == '{' {
					blank(start, k)
					tmplDepth = append(tmplDepth, depth)
					depth++
					return k + 2
				}
			}
			k++
		}
		blank(start, n)
		return n
	}
	for i < n {
		c := b[i]
		switch {
		case c == '/' && i+1 < n && b[i+1] == '/':
			j := i
			for j < n && b[j] != '\n' {
				j++
			}
			blank(i, j)
			i = j
		case c == '/' && i+1 < n && b[i+1] == '*':
			j := strings.Index(string(b[i+2:]), "*/")
			end := n
			if j >= 0 {
				end = i + 2 + j + 2
			}
			blank(i, end)
			i = end
		case c == '\'' || c == '"':
			j := i + 1
			for j < n && b[j] != c && b[j] != '\n' {
				if b[j] == '\\' {
					j++
				}
				j++
			}
			blank(i+1, j)
			i = j + 1
		case c == '`':
			i = inTemplate(i + 1)
		case c == '{':
			depth++
			i++
		case c == '}':
			depth--
			if len(tmplDepth) > 0 && tmplDepth[len(tmplDepth)-1] == depth {
				tmplDepth = tmplDepth[:len(tmplDepth)-1]
				i = inTemplate(i + 1)
				continue
			}
			i++
		default:
			i++
		}
	}
	return string(b)
}

// rewrite checks and rewrites a script. reserved are the realm's own
// globals that a declaration may not overwrite.
func rewrite(code string, reserved map[string]bool) (*program, error) {
	bare := stripLiterals(code)
	if m := reservedRE.FindString(bare); m != "" {
		return nil, &staticError{msg: "REPL: the name " + m + " is reserved. Use another name.", label: codemode.LabelOverwrite}
	}
	if importRE.MatchString(bare) || requireRE.MatchString(bare) || dynImpRE.MatchString(bare) {
		return nil, &staticError{msg: codemode.ImportRefused, label: codemode.LabelImport}
	}
	if withRE.MatchString(bare) {
		return nil, &staticError{msg: codemode.WithRefused, label: codemode.LabelUnsupported}
	}
	src := wrapHead + code + wrapTail
	prg, err := parser.ParseFile(nil, "repl.js", src, 0)
	if err != nil {
		msg := codemode.ParseFailed + "\n" + parseMessage(err, src)
		if strings.Contains(code, `"""`) || strings.Contains(code, `'''`) {
			msg += "\n" + codemode.TripleQuotes
		}
		return nil, &staticError{msg: msg, label: codemode.LabelSyntax}
	}
	body := mainBody(prg)
	if body == nil {
		return nil, &staticError{msg: codemode.ParseFailed, label: codemode.LabelSyntax}
	}
	off := len(wrapHead)
	pos := func(idx file.Idx) int { return int(idx) - 1 - off }
	slice := func(n ast.Node) string {
		a, z := pos(n.Idx0()), pos(n.Idx1())
		if a < 0 {
			a = 0
		}
		if z > len(code) {
			z = len(code)
		}
		if a > z {
			return ""
		}
		return code[a:z]
	}

	declared := map[string]bool{}
	lexical := map[string]bool{}
	var hoisted []string
	var out strings.Builder
	last := 0
	stmts := body.List
	// The last statement that is an expression is the result.
	lastExpr := -1
	for i := len(stmts) - 1; i >= 0; i-- {
		if _, empty := stmts[i].(*ast.EmptyStatement); empty {
			continue
		}
		if _, ok := stmts[i].(*ast.ExpressionStatement); ok {
			lastExpr = i
		}
		break
	}
	emit := func(st ast.Statement, text string) {
		a, z := pos(st.Idx0()), pos(st.Idx1())
		if a < last || z > len(code) || a > z {
			return
		}
		out.WriteString(code[last:a])
		out.WriteString(text)
		last = z
	}
	for i, st := range stmts {
		switch s := st.(type) {
		case *ast.LexicalDeclaration:
			var parts []string
			for _, b := range s.List {
				names := bindingNames(b.Target)
				for _, n := range names {
					declared[n] = true
					lexical[n] = true
				}
				target := slice(b.Target)
				if b.Initializer != nil {
					parts = append(parts, "("+target+" = ("+slice(b.Initializer)+"))")
				} else {
					for _, n := range names {
						parts = append(parts, "("+n+" = undefined)")
					}
				}
			}
			emit(st, ";"+strings.Join(parts, ", ")+";")
		case *ast.VariableStatement:
			var parts []string
			for _, b := range s.List {
				for _, n := range bindingNames(b.Target) {
					declared[n] = true
				}
				if b.Initializer != nil {
					parts = append(parts, "("+slice(b.Target)+" = ("+slice(b.Initializer)+"))")
				}
			}
			if len(parts) == 0 {
				emit(st, ";")
			} else {
				emit(st, ";"+strings.Join(parts, ", ")+";")
			}
		case *ast.FunctionDeclaration:
			if s.Function != nil && s.Function.Name != nil {
				n := string(s.Function.Name.Name)
				declared[n] = true
				hoisted = append(hoisted, n+" = "+slice(st)+";")
				emit(st, "")
			}
		case *ast.ClassDeclaration:
			if s.Class != nil && s.Class.Name != nil {
				n := string(s.Class.Name.Name)
				declared[n] = true
				lexical[n] = true
				emit(st, ";"+n+" = "+slice(st)+";")
			}
		case *ast.ExpressionStatement:
			if i == lastExpr {
				a, z := pos(st.Idx0()), pos(st.Idx1())
				if a >= last && z <= len(code) && a <= z {
					// Parentheses around the expression stay inside the return.
					for a > last && strings.ContainsRune("( \t\r\n", rune(code[a-1])) {
						a--
					}
					for a < len(code) && strings.ContainsRune(" \t\r\n", rune(code[a])) {
						a++
					}
					out.WriteString(code[last:a])
					expr := strings.TrimRight(code[a:z], " \t\r\n;")
					for strings.Count(expr, "(") > strings.Count(expr, ")") && z < len(code) {
						// a closing parenthesis after the statement's end
						j := z
						for j < len(code) && strings.ContainsRune(" \t\r\n", rune(code[j])) {
							j++
						}
						if j < len(code) && code[j] == ')' {
							expr += code[z : j+1]
							z = j + 1
							continue
						}
						break
					}
					out.WriteString("return (" + expr + ");")
					last = z
				}
			}
		}
	}
	out.WriteString(code[last:])

	var clash []string
	for n := range declared {
		if reserved[n] {
			clash = append(clash, n)
		}
	}
	if len(clash) > 0 {
		sort.Strings(clash)
		return nil, &staticError{
			msg:   "The script did not run: it would overwrite " + quoteList(clash) + ", which are already globals here. Use other names.",
			label: codemode.LabelOverwrite,
		}
	}
	p := &program{src: "(async function __replMain() {\n" + strings.Join(hoisted, "\n") + "\n" + out.String() + "\n})"}
	for n := range declared {
		p.declared = append(p.declared, n)
	}
	for n := range lexical {
		p.lexical = append(p.lexical, n)
	}
	sort.Strings(p.declared)
	sort.Strings(p.lexical)
	return p, nil
}

func quoteList(names []string) string {
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = "`" + n + "`"
	}
	return strings.Join(q, ", ")
}

// parseMessage is a parse error's text with the line numbers of the
// script (the wrapper's first line taken off).
func parseMessage(err error, src string) string {
	var list parser.ErrorList
	switch e := err.(type) {
	case parser.ErrorList:
		list = e
	case *parser.Error:
		list = parser.ErrorList{e}
	default:
		return err.Error()
	}
	var lines []string
	for _, e := range list {
		at := e.Offset
		if at > len(src) {
			at = len(src)
		}
		if at < 0 {
			at = 0
		}
		before := src[:at]
		line := strings.Count(before, "\n")
		if line < 1 {
			line = 1
		}
		col := at - strings.LastIndexByte(before, '\n')
		lines = append(lines, fmt.Sprintf("Line %d:%d %s", line, col, e.Message))
		if len(lines) >= 3 {
			break
		}
	}
	return strings.Join(lines, "\n")
}

// mainBody finds the body of the wrapper function.
func mainBody(prg *ast.Program) *ast.BlockStatement {
	if prg == nil || len(prg.Body) != 1 {
		return nil
	}
	es, ok := prg.Body[0].(*ast.ExpressionStatement)
	if !ok {
		return nil
	}
	fn, ok := es.Expression.(*ast.FunctionLiteral)
	if !ok {
		return nil
	}
	return fn.Body
}

// bindingNames lists the names a binding target declares.
func bindingNames(t ast.Node) []string {
	var out []string
	var walk func(n ast.Node)
	walk = func(n ast.Node) {
		switch x := n.(type) {
		case *ast.Identifier:
			out = append(out, string(x.Name))
		case *ast.ObjectPattern:
			for _, p := range x.Properties {
				switch pp := p.(type) {
				case *ast.PropertyShort:
					out = append(out, string(pp.Name.Name))
				case *ast.PropertyKeyed:
					walk(pp.Value)
				case *ast.SpreadElement:
					walk(pp.Expression)
				}
			}
			if x.Rest != nil {
				walk(x.Rest)
			}
		case *ast.ArrayPattern:
			for _, e := range x.Elements {
				if e != nil {
					walk(e)
				}
			}
			if x.Rest != nil {
				walk(x.Rest)
			}
		case *ast.AssignExpression:
			walk(x.Left)
		case *ast.SpreadElement:
			walk(x.Expression)
		}
	}
	walk(t)
	return out
}
