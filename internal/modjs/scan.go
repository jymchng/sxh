package modjs

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/dop251/goja/ast"
	"github.com/dop251/goja/file"
	"github.com/dop251/goja/parser"
	"github.com/evanw/esbuild/pkg/api"
)

// The static scan Claude Code runs on a hooks module's source at load
// and in `plugin validate` (spec-from-code.md §2.9): each file is
// transformed alone by esbuild (types and JSX stripped, nothing
// lowered), its import and export statements read and blanked, and the
// rest parsed with goja's parser; positions map back to the source
// through the transform's source map.

// Issue is one refusal of the scan.
type Issue struct {
	File    string // absolute
	Line    int
	Column  int
	Message string
}

func (i Issue) String() string {
	if i.Line > 0 {
		return fmt.Sprintf("%s (%s line %d, column %d)", i.Message, i.File, i.Line, i.Column)
	}
	return i.Message
}

// StateAddr is a $.state reference the scan read.
type StateAddr struct {
	Plugin string `json:"plugin"`
	Key    string `json:"key"`
}

func (s StateAddr) String() string { return s.Plugin + "." + s.Key }

// HookInfo is one `on` registration the scan read.
type HookInfo struct {
	Pattern     string   `json:"pattern"`
	Matcher     string   `json:"-"` // `{command=tally}`
	MatcherKeys []string `json:"-"`
	HasCatch    bool     `json:"hasCatch"`
	IsGate      bool     `json:"isGate"`
	DefaultKeys []string `json:"defaultKeys"`
	matchValues map[string]string
}

// Text is the hook as `plugin validate` prints it.
func (h HookInfo) Text() string {
	s := h.Pattern + h.Matcher
	if len(h.DefaultKeys) > 0 {
		s += " (default matcher key: " + strings.Join(h.DefaultKeys, ", ") + ")"
	}
	return s
}

// Report is what the scan read from a module: the lines of `plugin
// validate`, the uses plugin.register sees, and the refusals.
type Report struct {
	Entry       string
	Hooks       []HookInfo
	Calls       []string // "command.register", sorted
	Via         map[string]string
	Commands    []string
	Tools       []string
	Agents      []string
	EnvReads    []string
	EnvWrites   []string
	StateReads  []StateAddr
	StateWrites []StateAddr
	Hosts       []string
	// WasmFiles are the .wasm files $.wasm.compile names with a string
	// literal, absolute (each resolved from the file that calls);
	// WasmBytes is true when a call passes anything else (bytes made at
	// run time).
	WasmFiles []string
	WasmBytes bool
	BarToast  bool
	Issues    []Issue
}

// Gating events: a hook there decides whether something happens.
var gatingEvents = map[string]bool{
	"tool.call": true, "tool.check": true, "tool.judge": true, "tool.run": true, "prompt.submit": true,
	"config.set": true, "plugin.register": true, "classic.PreToolUse": true, "classic.PermissionRequest": true,
	"agent.spawn": true, "session.receive": true, "session.send": true,
}

var streamingEvents = map[string]bool{"turn.step": true, "process.spawn": true}

// KnownEvents is set by the host package: every engine, op and classic
// event name (the scan reports `"tool.calls" is not an event` for a name
// in a known namespace that is not one).
var KnownEvents func(string) bool

// ScanBundle scans every file of a built module and returns its
// refusals.
func ScanBundle(root string, b *Bundle) []Issue {
	r := ScanFiles(root, b.Entry, b.Files)
	return r.Issues
}

// Scan builds nothing: it reads entry and the plugin files it imports.
func Scan(root, entry string) *Report {
	b, err := Build(Options{Root: root, Entry: entry})
	if err != nil {
		abs := entry
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(root, entry)
		}
		return &Report{Entry: abs, Issues: []Issue{{File: abs, Message: err.Error()}}}
	}
	return ScanFiles(root, b.Entry, b.Files)
}

// ScanFiles scans the given files of one module.
func ScanFiles(root, entry string, files []string) *Report {
	s := &scanner{root: root, files: map[string]*srcFile{}, report: &Report{Entry: entry, Via: map[string]string{}},
		calls: map[string]bool{}, followed: map[*ast.FunctionLiteral]bool{}}
	for _, f := range files {
		sf, issue := s.load(f, f == entry)
		if issue != nil {
			s.report.Issues = append(s.report.Issues, *issue)
			continue
		}
		s.files[f] = sf
	}
	if len(s.report.Issues) > 0 {
		return s.report
	}
	if e := s.files[entry]; e != nil {
		s.scanEntry(e)
	}
	for _, f := range files {
		if sf := s.files[f]; sf != nil && f != entry {
			s.checkTopAwait(sf)
		}
	}
	for c := range s.calls {
		s.report.Calls = append(s.report.Calls, c)
	}
	sort.Strings(s.report.Calls)
	sort.Strings(s.report.Commands)
	sort.Strings(s.report.Tools)
	return s.report
}

type importBinding struct {
	source   string // as written
	imported string // "default", "*", or the name
	file     string // resolved plugin file, "" for claude-code
}

type srcFile struct {
	abs, rel    string
	isEntry     bool
	prog        *ast.Program
	fl          *file.File
	imports     map[string]importBinding
	exports     map[string]string // exported -> local
	exportStar  []string
	defaultExpr bool // export default <expression>
	topFuncs    map[string]*ast.FunctionLiteral
	topConsts   map[string]ast.Expression
	parent      map[ast.Node]ast.Node
	wrapper     *ast.FunctionLiteral
}

type scanner struct {
	root     string
	files    map[string]*srcFile
	report   *Report
	calls    map[string]bool
	followed map[*ast.FunctionLiteral]bool
}

func (s *scanner) issue(f *srcFile, n ast.Node, msg string) {
	is := Issue{File: f.abs, Message: msg}
	if n != nil {
		is.Line, is.Column = f.lineCol(n)
	}
	s.report.Issues = append(s.report.Issues, is)
}

func (s *scanner) pos(f *srcFile, n ast.Node) string {
	l, c := f.lineCol(n)
	return fmt.Sprintf("line %d, column %d", l, c)
}

// lineCol is the 1-based source position of n (the source map's columns
// are 0-based).
func (f *srcFile) lineCol(n ast.Node) (int, int) {
	p := f.fl.Position(int(n.Idx0()) - f.fl.Base())
	if p.Filename == f.abs {
		return p.Line, p.Column + 1
	}
	return p.Line, p.Column
}

const wrapHead = "(async function(){\n"

// load transforms and parses one file.
func (s *scanner) load(abs string, entry bool) (*srcFile, *Issue) {
	b, err := os.ReadFile(abs)
	if err != nil {
		return nil, &Issue{File: abs, Message: err.Error()}
	}
	rel := relOf(s.root, abs)
	res := api.Transform(string(b), api.TransformOptions{
		Loader:         loaderFor(abs),
		Sourcefile:     rel,
		Target:         api.ESNext,
		Format:         api.FormatDefault,
		JSX:            api.JSXTransform,
		JSXFactory:     "h",
		JSXFragment:    "Fragment",
		Sourcemap:      api.SourceMapExternal,
		SourcesContent: api.SourcesContentExclude,
		LogLevel:       api.LogLevelSilent,
		Charset:        api.CharsetUTF8,
		TsconfigRaw:    `{"compilerOptions":{"jsx":"react","jsxFactory":"h","jsxFragmentFactory":"Fragment","useDefineForClassFields":true}}`,
	})
	if len(res.Errors) > 0 {
		m := res.Errors[0]
		if m.Location != nil {
			return nil, &Issue{File: abs, Message: abs + " does not parse: " + parseErrorText(abs, m.Text, m.Location.LineText, m.Location.Line, m.Location.Column)}
		}
		return nil, &Issue{File: abs, Message: fmt.Sprintf("%s does not parse: %s", abs, m.Text)}
	}
	sf := &srcFile{abs: abs, rel: rel, isEntry: entry, imports: map[string]importBinding{}, exports: map[string]string{},
		topFuncs: map[string]*ast.FunctionLiteral{}, topConsts: map[string]ast.Expression{}, parent: map[ast.Node]ast.Node{}}
	code, err := s.blankModuleSyntax(sf, string(res.Code))
	if err != nil {
		return nil, &Issue{File: abs, Message: err.Error()}
	}
	src := wrapHead + code + "\n})"
	if len(res.Map) > 0 {
		var m map[string]any
		if json.Unmarshal(res.Map, &m) == nil {
			if mp, ok := m["mappings"].(string); ok {
				m["mappings"] = ";" + mp
			}
			m["sources"] = []string{abs}
			mb, _ := json.Marshal(m)
			src += "\n//# sourceMappingURL=data:application/json;base64," + base64.StdEncoding.EncodeToString(mb)
		}
	}
	prog, err := parser.ParseFile(nil, abs, src, parser.IgnoreRegExpErrors)
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "maximum") || strings.Contains(msg, "deep") {
			return nil, &Issue{File: abs, Message: "code nested too deep to scan (the parser stopped: " + msg + ")"}
		}
		return nil, &Issue{File: abs, Message: "the scan could not read " + abs + " (the parser stopped: " + msg + ")"}
	}
	sf.prog = prog
	sf.fl = prog.File
	if len(prog.Body) != 1 {
		return nil, &Issue{File: abs, Message: "the scan could not read " + abs}
	}
	es, _ := prog.Body[0].(*ast.ExpressionStatement)
	if es == nil {
		return nil, &Issue{File: abs, Message: "the scan could not read " + abs}
	}
	fn, _ := es.Expression.(*ast.FunctionLiteral)
	if fn == nil {
		return nil, &Issue{File: abs, Message: "the scan could not read " + abs}
	}
	sf.wrapper = fn
	depth := s.index(sf, fn, nil, 0)
	if depth > 2000 {
		return nil, &Issue{File: abs, Message: "code nested too deep to scan: more than 2000 scopes"}
	}
	for _, st := range fn.Body.List {
		switch x := st.(type) {
		case *ast.FunctionDeclaration:
			if x.Function.Name != nil {
				sf.topFuncs[string(x.Function.Name.Name)] = x.Function
			}
		case *ast.LexicalDeclaration:
			for _, b := range x.List {
				if id, ok := b.Target.(*ast.Identifier); ok && b.Initializer != nil {
					sf.topConsts[string(id.Name)] = b.Initializer
				}
			}
		case *ast.VariableStatement:
			for _, b := range x.List {
				if id, ok := b.Target.(*ast.Identifier); ok && b.Initializer != nil {
					sf.topConsts[string(id.Name)] = b.Initializer
				}
			}
		}
	}
	return sf, nil
}

func relOf(root, p string) string {
	r, err := filepath.Rel(root, p)
	if err != nil {
		return p
	}
	return filepath.ToSlash(r)
}

// blankModuleSyntax reads the top-level import and export statements of
// esbuild's output and replaces them by spaces (offsets kept), so that
// goja's script parser reads the rest.
func (s *scanner) blankModuleSyntax(sf *srcFile, code string) (string, error) {
	b := []byte(code)
	i := 0
	for i < len(b) {
		lineEnd := i
		for lineEnd < len(b) && b[lineEnd] != '\n' {
			lineEnd++
		}
		line := string(b[i:lineEnd])
		switch {
		case strings.HasPrefix(line, "import ") || strings.HasPrefix(line, "import{") || strings.HasPrefix(line, `import"`):
			end := stmtEnd(b, i)
			s.readImport(sf, string(b[i:end]))
			blank(b, i, end)
			lineEnd = end
		case strings.HasPrefix(line, "export default "):
			rest := strings.TrimPrefix(line, "export default ")
			name := ""
			if strings.HasPrefix(rest, "function ") || strings.HasPrefix(rest, "async function ") || strings.HasPrefix(rest, "function*") {
				name = declName(rest)
			}
			if name != "" {
				blank(b, i, i+len("export default "))
				sf.exports["default"] = name
			} else {
				copy(b[i:], "var __default= ")
				sf.exports["default"] = "__default"
				sf.defaultExpr = true
			}
		case strings.HasPrefix(line, "export {") || strings.HasPrefix(line, "export *") || strings.HasPrefix(line, "export{"):
			end := stmtEnd(b, i)
			s.readExportList(sf, string(b[i:end]))
			blank(b, i, end)
			lineEnd = end
		case strings.HasPrefix(line, "export "):
			rest := strings.TrimPrefix(line, "export ")
			for _, kw := range []string{"const ", "let ", "var "} {
				if strings.HasPrefix(rest, kw) {
					n := strings.TrimLeft(strings.TrimPrefix(rest, kw), " ")
					j := 0
					for j < len(n) && (isIdentChar(n[j])) {
						j++
					}
					if j > 0 {
						sf.exports[n[:j]] = n[:j]
					}
				}
			}
			if name := declName(rest); name != "" {
				sf.exports[name] = name
			}
			if strings.HasPrefix(rest, "class ") {
				n := strings.TrimPrefix(rest, "class ")
				j := 0
				for j < len(n) && isIdentChar(n[j]) {
					j++
				}
				sf.exports[n[:j]] = n[:j]
			}
			blank(b, i, i+len("export "))
		}
		i = lineEnd + 1
	}
	return string(b), nil
}

func isIdentChar(c byte) bool {
	return c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= 0x80
}

// declName is the name of `function name(`, `async function name(`,
// `function* name(`.
func declName(s string) string {
	s = strings.TrimPrefix(s, "async ")
	if !strings.HasPrefix(s, "function") {
		return ""
	}
	s = strings.TrimPrefix(s, "function")
	s = strings.TrimLeft(strings.TrimPrefix(strings.TrimLeft(s, " "), "*"), " ")
	j := 0
	for j < len(s) && isIdentChar(s[j]) {
		j++
	}
	return s[:j]
}

// stmtEnd finds the end of a statement starting at i: the `;` at depth 0
// outside strings, or the end of its line when there is none.
func stmtEnd(b []byte, i int) int {
	depth := 0
	var quote byte
	for j := i; j < len(b); j++ {
		c := b[j]
		if quote != 0 {
			if c == '\\' {
				j++
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'', '`':
			quote = c
		case '{':
			depth++
		case '}':
			depth--
		case ';':
			if depth <= 0 {
				return j + 1
			}
		case '\n':
			if depth <= 0 {
				return j
			}
		}
	}
	return len(b)
}

func blank(b []byte, from, to int) {
	for k := from; k < to && k < len(b); k++ {
		if b[k] != '\n' {
			b[k] = ' '
		}
	}
}

func unquote(s string) string {
	s = strings.TrimSpace(s)
	var out string
	if err := json.Unmarshal([]byte(s), &out); err == nil {
		return out
	}
	return strings.Trim(s, `"'`)
}

// readImport records the bindings of `import ... from "x"`.
func (s *scanner) readImport(sf *srcFile, stmt string) {
	stmt = strings.TrimSuffix(strings.TrimSpace(stmt), ";")
	stmt = strings.TrimSpace(strings.TrimPrefix(stmt, "import"))
	src := stmt
	clause := ""
	if k := strings.LastIndex(stmt, " from "); k >= 0 {
		clause, src = strings.TrimSpace(stmt[:k]), stmt[k+6:]
	}
	source := unquote(src)
	resolved := ""
	if strings.HasPrefix(source, ".") {
		resolved = resolveFile(filepath.Dir(sf.abs), source)
	}
	add := func(local, imported string) {
		sf.imports[local] = importBinding{source: source, imported: imported, file: resolved}
	}
	for clause != "" {
		switch {
		case strings.HasPrefix(clause, "{"):
			end := strings.Index(clause, "}")
			if end < 0 {
				return
			}
			for _, p := range strings.Split(clause[1:end], ",") {
				p = strings.TrimSpace(p)
				if p == "" {
					continue
				}
				imported, local := p, p
				if k := strings.Index(p, " as "); k >= 0 {
					imported, local = strings.TrimSpace(p[:k]), strings.TrimSpace(p[k+4:])
				}
				add(local, unquote(imported))
			}
			clause = strings.TrimLeft(strings.TrimPrefix(strings.TrimSpace(clause[end+1:]), ","), " ")
		case strings.HasPrefix(clause, "* as "):
			add(strings.TrimSpace(strings.TrimPrefix(clause, "* as ")), "*")
			clause = ""
		default:
			k := strings.Index(clause, ",")
			name := clause
			if k >= 0 {
				name, clause = clause[:k], strings.TrimSpace(clause[k+1:])
			} else {
				clause = ""
			}
			add(strings.TrimSpace(name), "default")
		}
	}
}

// resolveFile finds a relative import's plugin file as esbuild would.
func resolveFile(dir, spec string) string {
	p := filepath.Join(dir, spec)
	cands := []string{p}
	for _, e := range Extensions {
		cands = append(cands, p+e)
	}
	if ext := filepath.Ext(p); ext == ".js" || ext == ".jsx" || ext == ".mjs" || ext == ".cjs" {
		base := strings.TrimSuffix(p, ext)
		cands = append(cands, base+".ts", base+".tsx", base+".mts", base+".cts")
	}
	for _, e := range Extensions {
		cands = append(cands, filepath.Join(p, "index"+e))
	}
	for _, c := range cands {
		if st, err := os.Stat(c); err == nil && st.Mode().IsRegular() {
			return c
		}
	}
	return ""
}

// readExportList records `export { a as b }`, `export * from "x"`.
func (s *scanner) readExportList(sf *srcFile, stmt string) {
	stmt = strings.TrimSuffix(strings.TrimSpace(stmt), ";")
	stmt = strings.TrimSpace(strings.TrimPrefix(stmt, "export"))
	if strings.HasPrefix(stmt, "*") {
		k := strings.LastIndex(stmt, " from ")
		if k >= 0 {
			if strings.HasPrefix(stmt, "* as ") {
				name := strings.TrimSpace(stmt[5:k])
				sf.exports[name] = "*" + unquote(stmt[k+6:])
				return
			}
			sf.exportStar = append(sf.exportStar, unquote(stmt[k+6:]))
		}
		return
	}
	end := strings.Index(stmt, "}")
	if end < 0 {
		return
	}
	from := ""
	if k := strings.Index(stmt[end:], " from "); k >= 0 {
		from = unquote(stmt[end+k+6:])
	}
	for _, p := range strings.Split(strings.Trim(stmt[:end], "{ "), ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		local, exported := p, p
		if k := strings.Index(p, " as "); k >= 0 {
			local, exported = strings.TrimSpace(p[:k]), strings.TrimSpace(p[k+4:])
		}
		exported = unquote(exported)
		if from != "" {
			sf.exports[exported] = "@" + from + "#" + local
		} else {
			sf.exports[exported] = local
		}
	}
}

// index records parents and returns the deepest function nesting.
func (s *scanner) index(sf *srcFile, n ast.Node, parent ast.Node, depth int) int {
	if n == nil || reflect.ValueOf(n).IsNil() {
		return depth
	}
	if parent != nil {
		sf.parent[n] = parent
	}
	switch n.(type) {
	case *ast.FunctionLiteral, *ast.ArrowFunctionLiteral, *ast.BlockStatement, *ast.ClassLiteral:
		depth++
	}
	max := depth
	if depth > 2000 {
		return depth
	}
	for _, c := range children(n) {
		if d := s.index(sf, c, n, depth); d > max {
			max = d
		}
	}
	return max
}

var nodeType = reflect.TypeOf((*ast.Node)(nil)).Elem()

// children lists a node's child nodes, leaving out names that are not
// references (member names, non-computed keys, labels, declared names).
func children(n ast.Node) []ast.Node {
	switch x := n.(type) {
	case *ast.DotExpression:
		return []ast.Node{x.Left}
	case *ast.PrivateDotExpression:
		return []ast.Node{x.Left}
	case *ast.PropertyKeyed:
		if x.Computed {
			return []ast.Node{x.Key, x.Value}
		}
		return []ast.Node{x.Value}
	case *ast.PropertyShort:
		out := []ast.Node{&x.Name}
		if x.Initializer != nil {
			out = append(out, x.Initializer)
		}
		return out
	case *ast.MethodDefinition:
		if x.Computed {
			return []ast.Node{x.Key, x.Body}
		}
		return []ast.Node{x.Body}
	case *ast.FieldDefinition:
		var out []ast.Node
		if x.Computed {
			out = append(out, x.Key)
		}
		if x.Initializer != nil {
			out = append(out, x.Initializer)
		}
		return out
	case *ast.LabelledStatement:
		return []ast.Node{x.Statement}
	case *ast.BranchStatement, *ast.MetaProperty, *ast.Identifier:
		return nil
	case *ast.FunctionLiteral:
		out := []ast.Node{}
		if x.ParameterList != nil {
			out = append(out, x.ParameterList)
		}
		if x.Body != nil {
			out = append(out, x.Body)
		}
		return out
	case *ast.ClassLiteral:
		var out []ast.Node
		if x.SuperClass != nil {
			out = append(out, x.SuperClass)
		}
		for _, e := range x.Body {
			out = append(out, e)
		}
		return out
	}
	v := reflect.ValueOf(n)
	if v.Kind() == reflect.Ptr {
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return nil
	}
	var out []ast.Node
	add := func(f reflect.Value) {
		if !f.IsValid() {
			return
		}
		switch f.Kind() {
		case reflect.Interface, reflect.Ptr:
			if f.IsNil() {
				return
			}
			if nd, ok := f.Interface().(ast.Node); ok {
				out = append(out, nd)
			}
		case reflect.Struct:
			if f.CanAddr() {
				if nd, ok := f.Addr().Interface().(ast.Node); ok {
					if _, isID := nd.(*ast.Identifier); !isID {
						out = append(out, nd)
					}
				}
			}
		}
	}
	for i := 0; i < v.NumField(); i++ {
		f := v.Field(i)
		if !v.Type().Field(i).IsExported() {
			continue
		}
		if f.Kind() == reflect.Slice {
			for j := 0; j < f.Len(); j++ {
				add(f.Index(j))
			}
			continue
		}
		// Embedded Expression (Optional, OptionalChain, SpreadElement).
		add(f)
	}
	return out
}

// walk visits every node under n, calling visit(node); visit returns
// false to skip a subtree.
func walk(n ast.Node, visit func(ast.Node) bool) {
	if n == nil || reflect.ValueOf(n).IsNil() {
		return
	}
	if !visit(n) {
		return
	}
	for _, c := range children(n) {
		walk(c, visit)
	}
}

// boundNames lists the identifiers a binding target declares.
func boundNames(t ast.Node) []*ast.Identifier {
	var out []*ast.Identifier
	switch x := t.(type) {
	case *ast.Identifier:
		out = append(out, x)
	case *ast.ObjectPattern:
		for _, p := range x.Properties {
			switch q := p.(type) {
			case *ast.PropertyShort:
				out = append(out, &q.Name)
			case *ast.PropertyKeyed:
				out = append(out, boundNames(q.Value)...)
			}
		}
		if x.Rest != nil {
			out = append(out, boundNames(x.Rest)...)
		}
	case *ast.ArrayPattern:
		for _, e := range x.Elements {
			if e != nil {
				out = append(out, boundNames(e)...)
			}
		}
		if x.Rest != nil {
			out = append(out, boundNames(x.Rest)...)
		}
	case *ast.AssignExpression:
		out = append(out, boundNames(x.Left)...)
	case *ast.Binding:
		out = append(out, boundNames(x.Target)...)
	}
	return out
}

// declaredIn lists the names a function's body (and nested scopes)
// declare, with the declaring node: params, var/let/const, function and
// class names, catch params.
func declaredIn(body ast.Node) map[string][]ast.Node {
	out := map[string][]ast.Node{}
	add := func(id *ast.Identifier) { out[string(id.Name)] = append(out[string(id.Name)], id) }
	walk(body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.Binding:
			for _, id := range boundNames(x.Target) {
				add(id)
			}
		case *ast.ParameterList:
			for _, b := range x.List {
				for _, id := range boundNames(b.Target) {
					add(id)
				}
			}
			if x.Rest != nil {
				for _, id := range boundNames(x.Rest) {
					add(id)
				}
			}
		case *ast.FunctionLiteral:
			if x.Name != nil {
				add(x.Name)
			}
		case *ast.ClassLiteral:
			if x.Name != nil {
				add(x.Name)
			}
		case *ast.CatchStatement:
			if x.Parameter != nil {
				for _, id := range boundNames(x.Parameter) {
					add(id)
				}
			}
		case *ast.ForDeclaration:
			for _, id := range boundNames(x.Target) {
				add(id)
			}
		}
		return true
	})
	return out
}

// refsTo lists the identifier references named name under n (not
// declarations: those are in declaredIn).
func refsTo(sf *srcFile, n ast.Node, name string) []*ast.Identifier {
	decl := map[*ast.Identifier]bool{}
	for _, ds := range declaredIn(n) {
		for _, d := range ds {
			if id, ok := d.(*ast.Identifier); ok {
				decl[id] = true
			}
		}
	}
	var out []*ast.Identifier
	walk(n, func(x ast.Node) bool {
		if id, ok := x.(*ast.Identifier); ok && string(id.Name) == name && !decl[id] {
			out = append(out, id)
		}
		return true
	})
	return out
}

// fnParts returns a function node's parameters and body.
func fnParts(n ast.Node) (*ast.ParameterList, ast.Node, bool, bool) {
	switch f := n.(type) {
	case *ast.FunctionLiteral:
		return f.ParameterList, f.Body, f.Async, f.Generator
	case *ast.ArrowFunctionLiteral:
		var body ast.Node = f.Body
		if eb, ok := f.Body.(*ast.ExpressionBody); ok {
			body = eb.Expression
		}
		return f.ParameterList, body, f.Async, false
	}
	return nil, nil, false, false
}

// scanEntry checks the entry's module shape and follows `on` from
// register.
func (s *scanner) scanEntry(sf *srcFile) {
	local, ok := sf.exports["register"]
	if !ok {
		if d, isDefault := sf.exports["default"]; isDefault {
			if sf.defaultExpr {
				s.issue(sf, nil, "the default export is something other than a function declared at the top of this file")
				return
			}
			local = d
		} else if len(sf.exportStar) > 0 {
			s.issue(sf, nil, "register is not exported here by name; what `export *` re-exports from another file is not followed")
			return
		} else {
			s.issue(sf, nil, "exports no register(on, options) function")
			return
		}
	}
	if strings.HasPrefix(local, "@") || strings.HasPrefix(local, "*") {
		s.issue(sf, nil, "register is not exported here by name; what `export *` re-exports from another file is not followed")
		return
	}
	var fn ast.Node
	if f, ok := sf.topFuncs[local]; ok {
		fn = f
	} else if init, ok := sf.topConsts[local]; ok {
		switch init.(type) {
		case *ast.ArrowFunctionLiteral, *ast.FunctionLiteral:
			fn = init
		default:
			s.issue(sf, init, `"register" is exported as something other than a const function`)
			return
		}
	} else {
		s.issue(sf, nil, "no export named register (export function register(on, options) {...}) was not linked")
		return
	}
	params, body, _, _ := fnParts(fn)
	if params == nil || (len(params.List) == 0 && params.Rest == nil) {
		return // a register that takes no `on` registers nothing
	}
	if len(params.List) == 0 && params.Rest != nil {
		s.issue(sf, params.Rest, "on is passed into a rest parameter")
		return
	}
	first, isID := params.List[0].Target.(*ast.Identifier)
	if !isID || params.List[0].Initializer != nil {
		s.issue(sf, params.List[0].Target, "the parameter that receives on is not a plain name")
		return
	}
	var dupes = map[string]ast.Node{}
	s.followOn(sf, fn, body, string(first.Name), dupes)
}

// followOn checks every use of the name holding `on` inside a function.
func (s *scanner) followOn(sf *srcFile, fn ast.Node, body ast.Node, on string, dupes map[string]ast.Node) {
	if lf, ok := fn.(*ast.FunctionLiteral); ok {
		if s.followed[lf] {
			return
		}
		s.followed[lf] = true
	}
	if ds := declaredIn(body); len(ds[on]) > 0 {
		s.issue(sf, ds[on][0], fmt.Sprintf("%q is declared again (shadowed)", on))
		return
	}
	if _, isFn := fn.(*ast.FunctionLiteral); isFn {
		for _, id := range refsTo(sf, body, "arguments") {
			if enclosingFunc(sf, id) == fn {
				s.issue(sf, id, `"arguments" is read inside a function that holds on`)
				return
			}
		}
	}
	for _, id := range refsTo(sf, body, on) {
		parent := sf.parent[id]
		call, isCall := parent.(*ast.CallExpression)
		if isCall && call.Callee == ast.Expression(id) {
			s.onCall(sf, call, dupes)
			continue
		}
		if isCall {
			idx := -1
			for i, a := range call.ArgumentList {
				if a == ast.Expression(id) {
					idx = i
				}
				if _, spread := a.(*ast.SpreadElement); spread {
					s.issue(sf, call, fmt.Sprintf("%q is passed in a call with a spread argument", on))
					return
				}
			}
			if idx >= 0 {
				if callee, ok := call.Callee.(*ast.Identifier); ok {
					if f, ok := sf.topFuncs[string(callee.Name)]; ok {
						s.followParam(sf, f, idx, func(name string, ffn, fbody ast.Node) { s.followOn(sf, ffn, fbody, name, dupes) }, on)
						continue
					}
					if ib, ok := sf.imports[string(callee.Name)]; ok && ib.file != "" {
						if of := s.files[ib.file]; of != nil {
							if f := of.exportedFunc(ib.imported); f != nil {
								s.followParam(of, f, idx, func(name string, ffn, fbody ast.Node) { s.followOn(of, ffn, fbody, name, dupes) }, on)
								continue
							}
						}
					}
				}
				s.issue(sf, call, fmt.Sprintf("%q is passed to something other than a function named at the top of this file or imported from one of the module's own files", on))
				return
			}
		}
		if _, ok := parent.(*ast.SpreadElement); ok {
			s.issue(sf, id, fmt.Sprintf("%q is passed in a call with a spread argument", on))
			return
		}
		s.issue(sf, id, fmt.Sprintf("%q is used other than as a call or an argument to a function of the module's own (bound, spread or read)", on))
		return
	}
}

// exportedFunc finds an exported function declaration.
func (sf *srcFile) exportedFunc(name string) *ast.FunctionLiteral {
	local, ok := sf.exports[name]
	if !ok {
		return nil
	}
	return sf.topFuncs[local]
}

// followParam reads the parameter at idx of f and follows it.
func (s *scanner) followParam(sf *srcFile, f *ast.FunctionLiteral, idx int, follow func(name string, fn, body ast.Node), what string) {
	if f.ParameterList == nil {
		return
	}
	if idx >= len(f.ParameterList.List) {
		if f.ParameterList.Rest != nil {
			s.issue(sf, f.ParameterList.Rest, fmt.Sprintf("%s is passed into a rest parameter", what))
		}
		return
	}
	b := f.ParameterList.List[idx]
	id, ok := b.Target.(*ast.Identifier)
	if !ok || b.Initializer != nil {
		s.issue(sf, b.Target, fmt.Sprintf("the parameter that receives %s is not a plain name", what))
		return
	}
	follow(string(id.Name), f, f.Body)
}

func enclosingFunc(sf *srcFile, n ast.Node) ast.Node {
	for p := sf.parent[n]; p != nil; p = sf.parent[p] {
		if _, ok := p.(*ast.FunctionLiteral); ok {
			return p
		}
	}
	return nil
}

// nonArrowFunc is the nearest enclosing non-arrow function.
func (sf *srcFile) nonArrowFunc(n ast.Node) ast.Node { return enclosingFunc(sf, n) }

// onCall checks one on(...) call and the hook it registers.
func (s *scanner) onCall(sf *srcFile, call *ast.CallExpression, dupes map[string]ast.Node) {
	args := call.ArgumentList
	for _, a := range args {
		if _, ok := a.(*ast.SpreadElement); ok {
			s.issue(sf, call, `"on" is passed in a call with a spread argument`)
			return
		}
	}
	if len(args) == 0 {
		s.issue(sf, call, "on() takes (event, hook) or (event, matcher, hook); got no arguments")
		return
	}
	lit, ok := args[0].(*ast.StringLiteral)
	if !ok {
		if tl, isTpl := args[0].(*ast.TemplateLiteral); isTpl && len(tl.Expressions) == 0 && len(tl.Elements) == 1 {
			lit = &ast.StringLiteral{Idx: tl.OpenQuote, Value: tl.Elements[0].Parsed}
		} else {
			s.issue(sf, args[0], "the event name passed to on() is not a string literal")
			return
		}
	}
	name := string(lit.Value)
	if len(args) == 1 {
		s.issue(sf, call, fmt.Sprintf("on(%q) takes (event, hook); got no hook", name))
		return
	}
	if len(args) > 3 {
		s.issue(sf, call, fmt.Sprintf("on(%q) takes (event, hook) or (event, matcher, hook); got %d arguments", name, len(args)))
		return
	}
	if msg := checkPatternName(name); msg != "" {
		s.issue(sf, lit, msg)
		return
	}
	info := HookInfo{Pattern: name, matchValues: map[string]string{}}
	hookArg := args[len(args)-1]
	if len(args) == 3 {
		info.Matcher, info.MatcherKeys = s.matcherText(sf, args[1], info.matchValues)
	}
	key := name + info.Matcher
	if info.Matcher == "" {
		if first, ok := dupes[name]; ok {
			s.issue(sf, call, fmt.Sprintf("on(%q) is registered twice without a matcher; the first is at %s. If that isn't what you want, change the hook", name, s.pos(sf, first)))
			return
		}
		dupes[name] = call
	}
	_ = key
	base := strings.TrimPrefix(name, "!")
	info.IsGate = gatingEvents[base]
	if base == "ui.render" || base == "ui.press" || base == "ui.input" || base == "ui.select" || base == "ui.focus" {
		has := false
		for _, k := range info.MatcherKeys {
			if k == "plugin" {
				has = true
			}
		}
		if !has && info.Matcher != "" {
			info.DefaultKeys = []string{"plugin"}
		}
	}
	// The registration: a statement, or .catch(handler) and a statement.
	info.HasCatch = s.checkRegistration(sf, call, name)
	fn := s.hookFunc(sf, hookArg)
	if fn == nil {
		s.issue(sf, hookArg, fmt.Sprintf("the hook of on(%q) is not a function literal or the name of one", name))
		return
	}
	_, _, async, gen := fnParts(fn)
	if streamingEvents[name] && !(async && gen) {
		s.issue(sf, hookArg, fmt.Sprintf("the hook of on(%q) is not an async generator: %s streams, so it takes async function* ($, e, next) { ... }, which yields the chunks and returns the result", name, name))
		return
	}
	if gen && !streamingEvents[name] && !strings.Contains(name, ".") == false && !isNounStream(name) {
		s.issue(sf, hookArg, fmt.Sprintf("the hook of on(%q) is an async generator: only a streaming event named as itself (%q takes one); this pattern takes ($, e, next) => result", name, "turn.step"))
		return
	}
	s.report.Hooks = append(s.report.Hooks, info)
	s.hook(sf, fn, name)
}

// isNounStream: a plugin noun's stream (an unknown namespace) may take a
// generator; the host checks at load.
func isNounStream(name string) bool {
	if KnownEvents == nil {
		return false
	}
	return !KnownEvents(name) && !strings.HasSuffix(name, "*")
}

// checkPatternName reports a name the scan can refuse at once.
func checkPatternName(name string) string {
	s := name
	if strings.HasPrefix(s, "!") {
		s = s[1:]
		if strings.HasPrefix(s, "!") {
			return fmt.Sprintf("%q: \"!\" negates once", name)
		}
		if s == "*" {
			return fmt.Sprintf("%q selects no event", name)
		}
	}
	if s == "*" || strings.HasSuffix(s, ".*") || KnownEvents == nil || KnownEvents(s) {
		return ""
	}
	ns := s
	if i := strings.IndexByte(s, '.'); i >= 0 {
		ns = s[:i]
	}
	if coreNamespaces[ns] {
		return fmt.Sprintf("%q is not an event", s)
	}
	return ""
}

var coreNamespaces = map[string]bool{
	"tool": true, "ui": true, "agent": true, "prompt": true, "command": true, "config": true, "telemetry": true,
	"skill": true, "attribution": true, "vcs": true, "session": true, "plugin": true, "turn": true, "engine": true,
	"model": true, "audio": true, "mcp": true, "theme": true, "fs": true, "store": true, "state": true,
	"clock": true, "http": true, "process": true, "settings": true, "env": true, "wasm": true, "classic": true,
}

// checkRegistration enforces "it takes .catch(handler) where it is called
// and nothing else"; it reports whether a .catch is attached.
func (s *scanner) checkRegistration(sf *srcFile, call *ast.CallExpression, name string) bool {
	p := sf.parent[call]
	switch x := p.(type) {
	case *ast.ExpressionStatement, *ast.ExpressionBody:
		return false
	case *ast.DotExpression:
		if string(x.Identifier.Name) != "catch" {
			s.issue(sf, x, fmt.Sprintf("the registration of on(%q) is read for something other than .catch; a registration has .catch(handler) and nothing else", name))
			return false
		}
		cc, ok := sf.parent[x].(*ast.CallExpression)
		if !ok || cc.Callee != ast.Expression(x) {
			s.issue(sf, x, ".catch is read without being called")
			return false
		}
		for _, a := range cc.ArgumentList {
			if _, spread := a.(*ast.SpreadElement); spread {
				s.issue(sf, cc, ".catch() is called with a spread argument")
				return true
			}
		}
		if len(cc.ArgumentList) != 1 {
			s.issue(sf, cc, fmt.Sprintf(".catch() takes (handler); got %d arguments", len(cc.ArgumentList)))
			return true
		}
		switch q := sf.parent[cc].(type) {
		case *ast.ExpressionStatement, *ast.ExpressionBody:
		case *ast.DotExpression:
			s.issue(sf, q, ".catch(...) is followed by another member; a registration takes one .catch")
		default:
			s.issue(sf, cc, fmt.Sprintf("the registration of on(%q) is kept (assigned, passed, read, or returned from a nested function); it takes .catch(handler) where it is called and nothing else", name))
		}
		if h := s.hookFunc(sf, cc.ArgumentList[0]); h == nil {
			s.issue(sf, cc.ArgumentList[0], "the .catch handler is not a function literal or the name of one")
		} else {
			s.hook(sf, h, name)
		}
		return true
	default:
		s.issue(sf, call, fmt.Sprintf("the registration of on(%q) is kept (assigned, passed, read, or returned from a nested function); it takes .catch(handler) where it is called and nothing else", name))
	}
	return false
}

// hookFunc resolves a hook argument to its function node.
func (s *scanner) hookFunc(sf *srcFile, a ast.Expression) ast.Node {
	switch x := a.(type) {
	case *ast.ArrowFunctionLiteral, *ast.FunctionLiteral:
		return x
	case *ast.Identifier:
		if f, ok := sf.topFuncs[string(x.Name)]; ok {
			return f
		}
		if init, ok := sf.topConsts[string(x.Name)]; ok {
			switch init.(type) {
			case *ast.ArrowFunctionLiteral, *ast.FunctionLiteral:
				return init
			}
		}
		if ib, ok := sf.imports[string(x.Name)]; ok && ib.file != "" {
			if of := s.files[ib.file]; of != nil {
				if f := of.exportedFunc(ib.imported); f != nil {
					return f
				}
			}
		}
	}
	return nil
}

// matcherText renders an object-literal matcher as `{k=v,...}`.
func (s *scanner) matcherText(sf *srcFile, m ast.Expression, values map[string]string) (string, []string) {
	ol, ok := m.(*ast.ObjectLiteral)
	if !ok {
		if id, isID := m.(*ast.Identifier); isID {
			if init, ok := sf.topConsts[string(id.Name)]; ok {
				if o, ok := init.(*ast.ObjectLiteral); ok {
					ol = o
				}
			}
		}
		if ol == nil {
			return "{…}", nil
		}
	}
	var parts, keys []string
	for _, p := range ol.Value {
		pk, ok := p.(*ast.PropertyKeyed)
		if !ok {
			continue
		}
		k := keyName(pk.Key)
		v := literalText(pk.Value)
		keys = append(keys, k)
		values[k] = v
		parts = append(parts, k+"="+v)
	}
	if len(parts) == 0 {
		return "", keys
	}
	return "{" + strings.Join(parts, ",") + "}", keys
}

func keyName(k ast.Expression) string {
	switch x := k.(type) {
	case *ast.StringLiteral:
		return string(x.Value)
	case *ast.Identifier:
		return string(x.Name)
	case *ast.NumberLiteral:
		return x.Literal
	}
	return "?"
}

func literalText(v ast.Expression) string {
	switch x := v.(type) {
	case *ast.StringLiteral:
		return string(x.Value)
	case *ast.BooleanLiteral:
		return x.Literal
	case *ast.NumberLiteral:
		return x.Literal
	case *ast.NullLiteral:
		return "null"
	case *ast.RegExpLiteral:
		return x.Literal
	case *ast.ArrayLiteral:
		var p []string
		for _, e := range x.Value {
			p = append(p, literalText(e))
		}
		return strings.Join(p, "|")
	case *ast.ObjectLiteral:
		var p []string
		for _, q := range x.Value {
			if pk, ok := q.(*ast.PropertyKeyed); ok {
				p = append(p, keyName(pk.Key)+"="+literalText(pk.Value))
			}
		}
		return "{" + strings.Join(p, ",") + "}"
	}
	return "…"
}

// hook checks a hook's parameters and its uses of $ and next.
func (s *scanner) hook(sf *srcFile, fn ast.Node, event string) {
	params, body, _, _ := fnParts(fn)
	if params == nil {
		return
	}
	if params.Rest != nil {
		s.issue(sf, params.Rest, "a hook takes $, e or next into a rest parameter (it would hold next)")
		return
	}
	for _, b := range params.List {
		if b.Initializer != nil {
			s.issue(sf, b.Target, "a parameter of a hook has a default value")
			return
		}
	}
	if lf, ok := fn.(*ast.FunctionLiteral); ok {
		for _, id := range refsTo(sf, body, "arguments") {
			if enclosingFunc(sf, id) == ast.Node(lf) {
				s.issue(sf, id, `"arguments" is read inside a hook (it holds $)`)
				return
			}
		}
	}
	if len(params.List) == 0 {
		return
	}
	dollar, ok := params.List[0].Target.(*ast.Identifier)
	if !ok {
		s.issue(sf, params.List[0].Target, "the first parameter of a hook ($) is not a plain name (a pattern, a rest or a default)")
		return
	}
	s.followDollar(sf, fn, body, string(dollar.Name), "", event)
	if len(params.List) >= 3 {
		if next, ok := params.List[2].Target.(*ast.Identifier); ok {
			s.followNext(sf, body, string(next.Name), event)
		} else if event == "engine.create" {
			s.issue(sf, params.List[2].Target, "the third parameter of an engine.create hook (next) is not a plain name")
		}
	}
}

// followDollar checks every use of the name holding $ in a function.
func (s *scanner) followDollar(sf *srcFile, fn, body ast.Node, name, via, event string) {
	if lf, ok := fn.(*ast.FunctionLiteral); ok && via != "" {
		if s.followed[lf] {
			return
		}
		s.followed[lf] = true
	}
	if ds := declaredIn(body); len(ds[name]) > 0 {
		s.issue(sf, ds[name][0], fmt.Sprintf("%q (which holds $) is declared again (shadowed)", name))
		return
	}
	for _, id := range refsTo(sf, body, name) {
		s.dollarUse(sf, id, name, via, event)
	}
}

func (s *scanner) dollarUse(sf *srcFile, id *ast.Identifier, name, via, event string) {
	parent := sf.parent[id]
	switch p := parent.(type) {
	case *ast.DotExpression:
		if p.Left != ast.Expression(id) {
			break
		}
		noun := string(p.Identifier.Name)
		if event == "engine.create" {
			s.issue(sf, p, fmt.Sprintf("%q is passed on or bound inside an engine.create hook (its value is $)", name))
			return
		}
		gp := sf.parent[p]
		member, ok := gp.(*ast.DotExpression)
		if !ok || member.Left != ast.Expression(p) {
			if _, isBr := gp.(*ast.BracketExpression); isBr {
				s.issue(sf, gp, fmt.Sprintf("a computed member access on %q", "$."+noun))
				return
			}
			s.issue(sf, p, fmt.Sprintf("$.%s is used as a value (a noun of $ bound, passed or read) other than as the first argument of read($, source) or update($, target, fn)", noun))
			return
		}
		method := string(member.Identifier.Name)
		label := noun + "." + method
		call, isCall := sf.parent[member].(*ast.CallExpression)
		if !isCall || call.Callee != ast.Expression(member) {
			if noun == "plugin" {
				return // $.plugin.name, $.plugin.root are values
			}
			if _, opt := sf.parent[member].(*ast.Optional); opt {
				s.issue(sf, member, fmt.Sprintf("a computed or optional member access on %q", "$"))
				return
			}
			s.issue(sf, member, fmt.Sprintf("$.%s is used as a value (an event of $ bound, passed or read) instead of called", label))
			return
		}
		s.calls[label] = true
		if via != "" {
			s.report.Via[label] = via
		}
		s.literalArgs(sf, label, call)
		return
	case *ast.BracketExpression:
		s.issue(sf, p, `a computed or optional member access on "$"`)
		return
	case *ast.Optional, *ast.OptionalChain:
		s.issue(sf, id, `a computed or optional member access on "$"`)
		return
	case *ast.CallExpression:
		idx := -1
		for i, a := range p.ArgumentList {
			if _, spread := a.(*ast.SpreadElement); spread {
				s.issue(sf, p, "$ is passed in a call with a spread argument")
				return
			}
			if a == ast.Expression(id) {
				idx = i
			}
		}
		if idx < 0 {
			break
		}
		callee, ok := p.Callee.(*ast.Identifier)
		if !ok {
			s.issue(sf, p, "$ is passed to something other than a named function")
			return
		}
		cn := string(callee.Name)
		if ib, ok := sf.imports[cn]; ok && ib.source == "claude-code" && (ib.imported == "read" || ib.imported == "update") {
			s.stateHelper(sf, ib.imported, p)
			return
		}
		if f, ok := sf.topFuncs[cn]; ok {
			s.followParam(sf, f, idx, func(n string, ffn, fbody ast.Node) { s.followDollar(sf, ffn, fbody, n, cn, event) }, "$")
			return
		}
		if ib, ok := sf.imports[cn]; ok && ib.file != "" {
			if of := s.files[ib.file]; of != nil {
				if f := of.exportedFunc(ib.imported); f != nil {
					s.followParam(of, f, idx, func(n string, ffn, fbody ast.Node) { s.followDollar(of, ffn, fbody, n, cn, event) }, "$")
					return
				}
				s.issue(sf, p, "$ is passed to "+cn+": past an import $ is followed only into a function declaration (function name($) { ... }); a name bound to a function expression, outside the hook's own file")
				return
			}
		}
		if _, local := sf.topConsts[cn]; local {
			// A const arrow at the top of the hook's own file.
			if init := sf.topConsts[cn]; init != nil {
				if _, isArrow := init.(*ast.ArrowFunctionLiteral); isArrow {
					params, body, _, _ := fnParts(init)
					if params != nil && idx < len(params.List) {
						if pid, ok := params.List[idx].Target.(*ast.Identifier); ok {
							s.followDollar(sf, init, body, string(pid.Name), cn, event)
							return
						}
					}
				}
			}
		}
		s.issue(sf, p, "$ is passed to something other than a named function")
		return
	}
	s.issue(sf, id, "$ stands alone")
}

// literalArgs records and checks the literal arguments the scan reads.
func (s *scanner) literalArgs(sf *srcFile, label string, call *ast.CallExpression) {
	arg := func(i int) ast.Expression {
		if i < len(call.ArgumentList) {
			return call.ArgumentList[i]
		}
		return nil
	}
	switch label {
	case "env.get", "env.set":
		lit, ok := arg(0).(*ast.StringLiteral)
		if !ok {
			s.issue(sf, call, fmt.Sprintf("$.%s takes a literal name as its first argument, so the variables a module reads and writes can be listed", label))
			return
		}
		if label == "env.get" {
			s.report.EnvReads = appendUnique(s.report.EnvReads, string(lit.Value))
		} else {
			s.report.EnvWrites = appendUnique(s.report.EnvWrites, string(lit.Value))
		}
	case "state.get", "state.set":
		ref, ok := s.stateRef(sf, arg(0))
		if !ok {
			s.issue(sf, call, "$."+label+" takes a reference whose plugin and key are string literals ({ plugin: \"p\", key: \"k\" }, written there or in a const of this file; only id may be computed)")
			return
		}
		if label == "state.get" {
			s.report.StateReads = appendState(s.report.StateReads, ref)
		} else {
			s.report.StateWrites = appendState(s.report.StateWrites, ref)
		}
	case "wasm.compile":
		switch a := arg(0).(type) {
		case *ast.StringLiteral:
			// A literal path, spelled from the calling file.
			p := string(a.Value)
			switch {
			case !strings.HasPrefix(p, "./") && !strings.HasPrefix(p, "../"):
				s.issue(sf, call, fmt.Sprintf("$.wasm.compile's path %q is not relative: spell it from this file (\"./engine.wasm\")", p))
			case !strings.HasSuffix(p, ".wasm"):
				s.issue(sf, call, fmt.Sprintf("$.wasm.compile's path %q does not end in .wasm", p))
			default:
				abs := filepath.Join(filepath.Dir(sf.abs), filepath.FromSlash(p))
				if !slices.Contains(s.report.WasmFiles, abs) {
					s.report.WasmFiles = append(s.report.WasmFiles, abs)
				}
			}
		case nil:
		case *ast.TemplateLiteral, *ast.BinaryExpression:
			// A path that is no literal: the files a module compiles
			// could not be listed.
			s.issue(sf, call, "$.wasm.compile takes a string literal naming a .wasm file of the plugin's own, so the files a module compiles can be listed, or bytes")
		default:
			s.report.WasmBytes = true // bytes made at run time
		}
	case "command.register", "tool.register", "agent.register":
		name := ""
		if ol, ok := arg(0).(*ast.ObjectLiteral); ok {
			for _, p := range ol.Value {
				if pk, ok := p.(*ast.PropertyKeyed); ok && keyName(pk.Key) == "name" {
					if sl, ok := pk.Value.(*ast.StringLiteral); ok {
						name = string(sl.Value)
					}
				}
			}
		}
		if name == "" {
			return
		}
		switch label {
		case "command.register":
			s.report.Commands = appendUnique(s.report.Commands, name)
		case "tool.register":
			s.report.Tools = appendUnique(s.report.Tools, name)
		default:
			s.report.Agents = appendUnique(s.report.Agents, name)
		}
	case "ui.toast":
		if ol, ok := arg(1).(*ast.ObjectLiteral); ok {
			for _, p := range ol.Value {
				if pk, ok := p.(*ast.PropertyKeyed); ok && keyName(pk.Key) == "place" {
					if sl, ok := pk.Value.(*ast.StringLiteral); ok && string(sl.Value) == "bar" {
						s.report.BarToast = true
					}
				}
			}
		}
	case "http.fetch":
		if sl, ok := arg(0).(*ast.StringLiteral); ok {
			if u, err := url.Parse(string(sl.Value)); err == nil && u.Host != "" {
				s.report.Hosts = appendUnique(s.report.Hosts, u.Host)
			}
		}
	}
}

// stateRef reads a literal { plugin, key } (inline, or a const of the
// file, or an atom const).
func (s *scanner) stateRef(sf *srcFile, e ast.Expression) (StateAddr, bool) {
	if id, ok := e.(*ast.Identifier); ok {
		init, ok := sf.topConsts[string(id.Name)]
		if !ok {
			return StateAddr{}, false
		}
		e = init
	}
	if call, ok := e.(*ast.CallExpression); ok {
		if cid, ok := call.Callee.(*ast.Identifier); ok {
			if ib, ok := sf.imports[string(cid.Name)]; ok && ib.source == "claude-code" && (ib.imported == "atom" || ib.imported == "memberOf") && len(call.ArgumentList) > 0 {
				return s.stateRef(sf, call.ArgumentList[0])
			}
		}
		return StateAddr{}, false
	}
	ol, ok := e.(*ast.ObjectLiteral)
	if !ok {
		return StateAddr{}, false
	}
	var a StateAddr
	for _, p := range ol.Value {
		pk, ok := p.(*ast.PropertyKeyed)
		if !ok {
			continue
		}
		sl, isLit := pk.Value.(*ast.StringLiteral)
		switch keyName(pk.Key) {
		case "plugin":
			if !isLit {
				return StateAddr{}, false
			}
			a.Plugin = string(sl.Value)
		case "key":
			if !isLit {
				return StateAddr{}, false
			}
			a.Key = string(sl.Value)
		}
	}
	return a, a.Plugin != "" && a.Key != ""
}

// stateHelper records read($, source) and update($, target, fn).
func (s *scanner) stateHelper(sf *srcFile, which string, call *ast.CallExpression) {
	if len(call.ArgumentList) < 2 {
		return
	}
	src := call.ArgumentList[1]
	refs := s.derivedRefs(sf, src, 0)
	if refs == nil {
		if c, ok := src.(*ast.CallExpression); ok {
			if cid, ok := c.Callee.(*ast.Identifier); ok {
				if ib, ok := sf.imports[string(cid.Name)]; ok && ib.imported == "memberOf" && len(c.ArgumentList) > 0 {
					refs = s.derivedRefs(sf, c.ArgumentList[0], 0)
				}
			}
		}
	}
	if refs == nil {
		s.issue(sf, call, "$ is passed to the state library's "+which+" with a source the scan cannot read: write the reference as a const of this file ({ plugin, key }, or atom(...)), or write the reference at the call")
		return
	}
	for _, r := range refs {
		if which == "read" {
			s.calls["state.get"] = true
			s.report.StateReads = appendState(s.report.StateReads, r)
		} else {
			s.calls["state.get"] = true
			s.calls["state.set"] = true
			s.report.StateWrites = appendState(s.report.StateWrites, r)
		}
	}
}

func (s *scanner) derivedRefs(sf *srcFile, e ast.Expression, depth int) []StateAddr {
	if depth > 8 {
		return nil
	}
	if r, ok := s.stateRef(sf, e); ok {
		return []StateAddr{r}
	}
	if id, ok := e.(*ast.Identifier); ok {
		if init, ok := sf.topConsts[string(id.Name)]; ok {
			if c, ok := init.(*ast.CallExpression); ok {
				if cid, ok := c.Callee.(*ast.Identifier); ok {
					if ib, ok := sf.imports[string(cid.Name)]; ok && ib.imported == "derive" && len(c.ArgumentList) > 0 {
						if al, ok := c.ArgumentList[0].(*ast.ArrayLiteral); ok {
							var out []StateAddr
							for _, x := range al.Value {
								rs := s.derivedRefs(sf, x, depth+1)
								if rs == nil {
									return nil
								}
								out = append(out, rs...)
							}
							return out
						}
					}
				}
			}
		}
	}
	return nil
}

// followNext checks the hook's next: called, its members read,
// destructured into plain keys; never assigned or bound to another name.
func (s *scanner) followNext(sf *srcFile, body ast.Node, name, event string) {
	if ds := declaredIn(body); len(ds[name]) > 0 {
		s.issue(sf, ds[name][0], fmt.Sprintf("%q (the continuation) is declared again (shadowed); rename the inner binding", name))
		return
	}
	for _, id := range refsTo(sf, body, name) {
		switch p := sf.parent[id].(type) {
		case *ast.CallExpression:
			if p.Callee == ast.Expression(id) {
				if event == "engine.create" {
					s.engineCreateNext(sf, p)
				}
				continue
			}
		case *ast.DotExpression:
			if string(p.Identifier.Name) == "to" {
				call, ok := sf.parent[p].(*ast.CallExpression)
				if !ok || call.Callee != ast.Expression(p) {
					s.issue(sf, p, fmt.Sprintf("%q (the hook's next) is bound to another name; next.to is reached only on the hook's own next", name))
					continue
				}
				if len(call.ArgumentList) != 2 {
					s.issue(sf, call, "next.to takes (e, tier)")
					continue
				}
				if _, ok := call.ArgumentList[1].(*ast.StringLiteral); !ok {
					s.issue(sf, call.ArgumentList[1], "next.to takes its tier as a string literal")
				}
			}
			continue
		case *ast.Binding:
			if p.Initializer == ast.Expression(id) {
				if op, ok := p.Target.(*ast.ObjectPattern); ok {
					plain := op.Rest == nil
					for _, q := range op.Properties {
						if pk, ok := q.(*ast.PropertyKeyed); ok && pk.Computed {
							plain = false
						}
					}
					if plain {
						continue
					}
				}
				s.issue(sf, p, fmt.Sprintf("%q (the hook's next) is bound to another name; next.to is reached only on the hook's own next", name))
				continue
			}
		case *ast.AssignExpression:
			if p.Right == ast.Expression(id) {
				s.issue(sf, p, fmt.Sprintf("%q (the hook's next) is assigned to another name; next.to is reached only on the hook's own next", name))
				continue
			}
		case *ast.BracketExpression:
			s.issue(sf, p, fmt.Sprintf("a computed member access on %q", name))
			continue
		}
	}
}

// engineCreateNext checks the one engine.create form: the value of
// next(e) destructured into a const object pattern of plain keys.
func (s *scanner) engineCreateNext(sf *srcFile, call *ast.CallExpression) {
	var n ast.Node = call
	if aw, ok := sf.parent[n].(*ast.AwaitExpression); ok {
		n = aw
	}
	b, ok := sf.parent[n].(*ast.Binding)
	if ok {
		if op, isObj := b.Target.(*ast.ObjectPattern); isObj {
			if decl, isLex := sf.parent[b].(*ast.LexicalDeclaration); isLex && decl.Token.String() == "const" {
				for _, q := range op.Properties {
					switch pk := q.(type) {
					case *ast.PropertyKeyed:
						if pk.Computed {
							s.issue(sf, pk, "a computed key in the pattern that takes next(e) at engine.create")
							return
						}
						if _, plain := pk.Value.(*ast.Identifier); !plain {
							s.issue(sf, pk, "a nested pattern or a default in the pattern that takes next(e) at engine.create")
							return
						}
					case *ast.PropertyShort:
						if pk.Initializer != nil {
							s.issue(sf, pk, "a nested pattern or a default in the pattern that takes next(e) at engine.create")
							return
						}
					}
				}
				return
			}
		}
	}
	s.issue(sf, call, "the value of next(e) at engine.create is spread other than into an object literal")
}

// checkTopAwait refuses a top-level await outside the entry.
func (s *scanner) checkTopAwait(sf *srcFile) {
	walk(sf.wrapper.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FunctionLiteral, *ast.ArrowFunctionLiteral, *ast.ClassLiteral:
			return false
		case *ast.AwaitExpression:
			s.issue(sf, x, "a top-level await in a file the entry imports; the environment links the entry alone as an async module")
			return false
		case *ast.ForOfStatement:
			if x.Await {
				s.issue(sf, x, "a top-level await in a file the entry imports; the environment links the entry alone as an async module")
				return false
			}
		}
		return true
	})
	walk(sf.wrapper.Body, func(n ast.Node) bool {
		var pl *ast.ParameterList
		switch x := n.(type) {
		case *ast.FunctionLiteral:
			pl = x.ParameterList
		case *ast.ArrowFunctionLiteral:
			pl = x.ParameterList
		}
		if pl != nil && len(pl.List) > 1000 {
			s.issue(sf, n, "a function with more than 1,000 parameters")
		}
		return true
	})
}

func appendUnique(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

func appendState(list []StateAddr, v StateAddr) []StateAddr {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

// Lines renders the report as `plugin validate` prints it, each line
// prefixed by the module's path relative to hooks.json ("./register.tsx").
func (r *Report) Lines(module string) []string {
	var out []string
	if len(r.Hooks) > 0 {
		var hs []string
		for _, h := range r.Hooks {
			hs = append(hs, h.Text())
		}
		out = append(out, module+" hooks: "+strings.Join(hs, ", "))
	} else {
		out = append(out, module+" hooks: nothing")
	}
	for _, h := range r.Hooks {
		if h.Pattern == "command.run" {
			if c, ok := h.matchValues["command"]; ok {
				for _, own := range r.Commands {
					if own == c {
						out = append(out, module+" answers its own command: "+h.Pattern+h.Matcher)
					}
				}
			}
		}
	}
	for _, h := range r.Hooks {
		if h.IsGate && !h.HasCatch {
			out = append(out, module+" gating hook without .catch: "+h.Pattern+h.Matcher)
		}
	}
	if len(r.Calls) > 0 {
		var cs []string
		for _, c := range r.Calls {
			t := "$." + c
			if via := r.Via[c]; via != "" {
				t += " (via " + via + ")"
			}
			cs = append(cs, t)
		}
		out = append(out, module+" calls: "+strings.Join(cs, ", "))
	} else {
		out = append(out, module+" calls: nothing on $")
	}
	if len(r.Commands) > 0 {
		out = append(out, module+" spelled at $.command.register: "+strings.Join(r.Commands, ", "))
	}
	if len(r.Tools) > 0 {
		out = append(out, module+" spelled at $.tool.register: "+strings.Join(r.Tools, ", "))
	}
	if len(r.Agents) > 0 {
		out = append(out, module+" spelled at $.agent.register: "+strings.Join(r.Agents, ", "))
	}
	if r.BarToast {
		out = append(out, module+" may draw a footer line with no plugin name")
	}
	if len(r.EnvReads) > 0 {
		out = append(out, module+" env reads: "+strings.Join(r.EnvReads, ", "))
	}
	if len(r.EnvWrites) > 0 {
		out = append(out, module+" env writes: "+strings.Join(r.EnvWrites, ", "))
	}
	if len(r.StateWrites) > 0 {
		out = append(out, module+" state writes: "+joinState(r.StateWrites))
	}
	if len(r.StateReads) > 0 {
		out = append(out, module+" state reads: "+joinState(r.StateReads))
	}
	return out
}

func joinState(list []StateAddr) string {
	var p []string
	for _, a := range list {
		p = append(p, a.String())
	}
	return strings.Join(p, ", ")
}
