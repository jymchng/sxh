package application

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"sort"
	"strings"
	"testing"
)

// The registry lock (Services.ext.mu) is never taken by a function that
// holds it, not even for reading: a second RLock waits for a writer that
// waits for the first, and the whole daemon stands still (ci of
// 2026-12-22: monitorHookList called shellMod under the lock). The check
// reads the package's source, so it holds without the unlucky timing.
func TestRegistryLockIsNotTakenTwice(t *testing.T) {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", func(f fs.FileInfo) bool { return !strings.HasSuffix(f.Name(), "_test.go") }, 0)
	if err != nil {
		t.Fatal(err)
	}
	funcs := map[string][]*ast.FuncDecl{}
	for _, f := range pkgs["application"].Files {
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Body != nil {
				funcs[fn.Name.Name] = append(funcs[fn.Name.Name], fn)
			}
		}
	}
	held := map[string][]string{} // function: what it calls under the lock
	calls := map[string]map[string]bool{}
	locks := map[string]bool{}
	for name, list := range funcs {
		calls[name] = map[string]bool{}
		for _, fn := range list {
			owner := receiverType(fn)
			for _, ev := range lockEvents(fn) {
				if ev.lock {
					locks[name] = true
				}
				if ev.call == "" || !callsOwn(ev, owner, funcs) {
					continue
				}
				calls[name][ev.call] = true
				if ev.held {
					held[name] = append(held[name], ev.call)
				}
			}
		}
	}
	for grew := true; grew; {
		grew = false
		for name, cs := range calls {
			for c := range cs {
				if locks[c] && !locks[name] {
					locks[name], grew = true, true
				}
			}
		}
	}
	if !locks["Module"] || !locks["shellMod"] {
		t.Fatal("the check no longer finds the lock in Services.Module and its callers")
	}
	var bad []string
	for name, cs := range held {
		for _, c := range cs {
			if locks[c] {
				bad = append(bad, name+" calls "+c)
			}
		}
	}
	sort.Strings(bad)
	if len(bad) > 0 {
		t.Fatalf("with the registry lock held:\n%s", strings.Join(bad, "\n"))
	}
}

type lockEvent struct {
	lock, held bool
	call       string // the method or function called
	recv       string // the text of its receiver
}

// lockEvents lists a function's calls in source order, with whether the
// registry lock is held there. A function literal runs at another time.
func lockEvents(fn *ast.FuncDecl) (out []lockEvent) {
	held := false
	deferred := map[*ast.CallExpr]bool{}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.DeferStmt:
			deferred[n.Call] = true
		case *ast.CallExpr:
			switch f := n.Fun.(type) {
			case *ast.Ident:
				out = append(out, lockEvent{call: f.Name, held: held})
			case *ast.SelectorExpr:
				recv := exprText(f.X)
				if strings.HasSuffix(recv, ".ext.mu") {
					switch f.Sel.Name {
					case "Lock", "RLock":
						out = append(out, lockEvent{lock: true})
						held = true
					case "Unlock", "RUnlock":
						if !deferred[n] {
							held = false
						}
					}
					return true
				}
				out = append(out, lockEvent{call: f.Sel.Name, recv: recv, held: held})
			}
		}
		return true
	})
	return out
}

func exprText(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return exprText(e.X) + "." + e.Sel.Name
	}
	return "?"
}

func receiverType(fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return ""
	}
	e := fn.Recv.List[0].Type
	if p, ok := e.(*ast.StarExpr); ok {
		e = p.X
	}
	return exprText(e)
}

// callsOwn reports whether a call is one of this package's functions, or
// a method on the services ("s", "m.s") or on the receiver itself.
func callsOwn(ev lockEvent, owner string, funcs map[string][]*ast.FuncDecl) bool {
	for _, fn := range funcs[ev.call] {
		switch r := receiverType(fn); {
		case ev.recv == "":
			if r == "" {
				return true
			}
		case r == "Services" && (ev.recv == "s" || strings.HasSuffix(ev.recv, ".s")):
			return true
		case r == owner && r != "" && !strings.Contains(ev.recv, "."):
			return true
		}
	}
	return false
}
