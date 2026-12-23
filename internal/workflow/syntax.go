package workflow

import (
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/dop251/goja/ast"
	"github.com/dop251/goja/parser"
	"github.com/dop251/goja/token"
)

const checkHead = "(async () => {\n"

// parseBody parses text as the body of the async function the script
// runs in.
func parseBody(text string) (*ast.Program, *parser.Error) {
	prg, err := parser.ParseFile(nil, "", checkHead+text+"\n})", 0)
	if err == nil {
		return prg, nil
	}
	var list parser.ErrorList
	if errors.As(err, &list) && len(list) > 0 {
		return nil, list[0]
	}
	var one *parser.Error
	if errors.As(err, &one) {
		return nil, one
	}
	return nil, &parser.Error{Message: err.Error(), Offset: -1}
}

// CheckSyntax reports a parse error of text (a script body, or a whole
// script with its export blanked) in Claude Code's words (V), with the
// line of full it falls on.
func CheckSyntax(text, full string) error {
	_, perr := parseBody(text)
	if perr == nil {
		return nil
	}
	return fmt.Errorf("%s", parseErrorText(perr, text, full))
}

func parseErrorText(perr *parser.Error, text, full string) string {
	msg := perr.Message
	if strings.HasPrefix(msg, "Unexpected ") {
		msg = "Unexpected token" // acorn's word for all of them
	}
	if perr.File == nil || perr.Offset < 0 {
		return fmt.Sprintf("Script parse error: %s. %s", msg, ParseHint)
	}
	pos := perr.File.Position(perr.Offset)
	line := pos.Line - 1 // the wrapper's first line
	lines := strings.Split(text, "\n")
	if line < 1 || line > len(lines) {
		return fmt.Sprintf("Script parse error: %s. %s", msg, ParseHint)
	}
	src := []rune(lines[line-1])
	col := pos.Column - 1
	s := max(0, min(col, len(src)))
	a := max(0, min(s-40, len(src)-80))
	end := min(len(src), a+80)
	shown := string(src[a:end])
	caret := strings.Repeat(" ", s-a) + "^"
	// Claude Code's parser (acorn) reports the position in the whole
	// script.
	if off := strings.Index(full, text); off > 0 {
		line += strings.Count(full[:off], "\n")
	}
	return fmt.Sprintf("Script parse error: %s (%d:%d)\n\n%s\n%s\n\n%s", msg, line, s, shown, caret, ParseHint)
}

// blankExport replaces the script's leading "export" keyword with
// spaces, so that the script parses as a function body.
func blankExport(script string) string {
	src := []rune(script)
	i := skipTrivia(src, 0)
	if hasWordAt(src, i, "export") && !wordAfter(src, i+6) {
		return string(src[:i]) + "      " + string(src[i+6:])
	}
	return script
}

// astMetaProblem explains a meta statement the literal parser refused,
// as Claude Code's parser path does (A, G, I, K and M): "" when it has
// nothing to add.
func astMetaProblem(script string) string {
	blank := blankExport(script)
	if blank == script {
		return errMetaFirst
	}
	prg, perr := parseBody(blank)
	if perr != nil || len(prg.Body) == 0 {
		return ""
	}
	es, ok := prg.Body[0].(*ast.ExpressionStatement)
	if !ok {
		return ""
	}
	fn, ok := es.Expression.(*ast.ArrowFunctionLiteral)
	if !ok {
		return ""
	}
	body, ok := fn.Body.(*ast.BlockStatement)
	if !ok || len(body.List) == 0 {
		return errMetaFirst
	}
	decl, ok := body.List[0].(*ast.LexicalDeclaration)
	if !ok || decl.Token != token.CONST || len(decl.List) != 1 {
		return errMetaFirst
	}
	id, ok := decl.List[0].Target.(*ast.Identifier)
	obj, isObj := decl.List[0].Initializer.(*ast.ObjectLiteral)
	if !ok || id.Name != "meta" || !isObj {
		return errMetaFirst
	}
	v, reason := astObject(obj)
	if reason != "" {
		return "meta must be a pure literal: " + reason
	}
	if _, err := metaFrom(v); err != nil {
		return err.Error()
	}
	return ""
}

func astObject(o *ast.ObjectLiteral) (any, string) {
	out := &jsObject{vals: map[string]any{}}
	for _, p := range o.Value {
		kp, ok := p.(*ast.PropertyKeyed)
		if !ok {
			return nil, "only plain properties allowed in meta"
		}
		if kp.Computed {
			return nil, "computed keys not allowed in meta"
		}
		if kp.Kind != ast.PropertyKindValue {
			return nil, "methods/accessors not allowed in meta"
		}
		var key string
		switch k := kp.Key.(type) {
		case *ast.Identifier:
			key = k.Name.String()
		case *ast.StringLiteral:
			key = k.Value.String()
		case *ast.NumberLiteral:
			key = fmt.Sprint(k.Value)
		default:
			return nil, fmt.Sprintf("unsupported key type in meta: %s", nodeType(kp.Key))
		}
		if reservedKeys[key] {
			return nil, "reserved key name not allowed in meta: " + key
		}
		v, reason := astValue(kp.Value)
		if reason != "" {
			return nil, reason
		}
		if _, dup := out.vals[key]; !dup {
			out.keys = append(out.keys, key)
		}
		out.vals[key] = v
	}
	return out, ""
}

func astValue(e ast.Expression) (any, string) {
	switch x := e.(type) {
	case *ast.StringLiteral:
		return x.Value.String(), ""
	case *ast.NumberLiteral:
		switch n := x.Value.(type) {
		case int64:
			return float64(n), ""
		case float64:
			return n, ""
		}
		return x.Value, ""
	case *ast.BooleanLiteral:
		return x.Value, ""
	case *ast.NullLiteral:
		return nil, ""
	case *ast.ArrayLiteral:
		list := []any{}
		for _, el := range x.Value {
			if el == nil {
				return nil, "sparse arrays not allowed"
			}
			if _, ok := el.(*ast.SpreadElement); ok {
				return nil, "spread not allowed in meta"
			}
			v, reason := astValue(el)
			if reason != "" {
				return nil, reason
			}
			list = append(list, v)
		}
		return list, ""
	case *ast.ObjectLiteral:
		return astObject(x)
	case *ast.TemplateLiteral:
		if len(x.Expressions) > 0 {
			return nil, "template interpolation not allowed in meta"
		}
		var b strings.Builder
		for _, el := range x.Elements {
			b.WriteString(el.Parsed.String())
		}
		return b.String(), ""
	case *ast.UnaryExpression:
		if x.Operator == token.MINUS {
			if n, ok := x.Operand.(*ast.NumberLiteral); ok {
				v, _ := astValue(n)
				if f, ok := v.(float64); ok {
					return -f, ""
				}
			}
		}
		return nil, "only negative-number unary allowed in meta"
	}
	return nil, "non-literal node type in meta: " + nodeType(e)
}

// nodeType names a node as ESTree does where the names differ.
func nodeType(n ast.Node) string {
	t := reflect.TypeOf(n)
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Name() {
	case "Identifier":
		return "Identifier"
	case "CallExpression":
		return "CallExpression"
	case "DotExpression", "BracketExpression":
		return "MemberExpression"
	case "BinaryExpression":
		return "BinaryExpression"
	case "FunctionLiteral":
		return "FunctionExpression"
	case "ArrowFunctionLiteral":
		return "ArrowFunctionExpression"
	case "NewExpression":
		return "NewExpression"
	case "ConditionalExpression":
		return "ConditionalExpression"
	case "TemplateLiteral":
		return "TemplateLiteral"
	case "RegExpLiteral", "StringLiteral", "NumberLiteral":
		return "Literal"
	}
	return t.Name()
}

// UsesNondeterminism is Claude Code's R$r: the script reads Date.now,
// Math.random or calls new Date() without arguments.
func UsesNondeterminism(script string) bool {
	prg, perr := parseBody(blankExport(script))
	if perr != nil {
		return false
	}
	found := false
	walk(reflect.ValueOf(prg), func(n any) {
		switch x := n.(type) {
		case *ast.DotExpression:
			if id, ok := x.Left.(*ast.Identifier); ok {
				o, p := id.Name.String(), x.Identifier.Name.String()
				if (o == "Date" && p == "now") || (o == "Math" && p == "random") {
					found = true
				}
			}
		case *ast.NewExpression:
			if id, ok := x.Callee.(*ast.Identifier); ok && id.Name.String() == "Date" && len(x.ArgumentList) == 0 {
				found = true
			}
		}
	})
	return found
}

var nodeIface = reflect.TypeOf((*ast.Node)(nil)).Elem()

// walk visits every AST node under v.
func walk(v reflect.Value, visit func(any)) {
	switch v.Kind() {
	case reflect.Interface:
		if !v.IsNil() {
			walk(v.Elem(), visit)
		}
	case reflect.Pointer:
		if v.IsNil() {
			return
		}
		if v.Type().Implements(nodeIface) {
			visit(v.Interface())
		}
		walk(v.Elem(), visit)
	case reflect.Struct:
		if pkg := v.Type().PkgPath(); pkg == "github.com/dop251/goja/file" || pkg == "github.com/dop251/goja/unistring" {
			return
		}
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				walk(v.Field(i), visit)
			}
		}
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			walk(v.Index(i), visit)
		}
	}
}
