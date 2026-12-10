package jsrt

import (
	"sync"

	"github.com/dop251/goja"
)

// Compiled programs are kept by name and source: every runtime that
// runs the same script (the globals, a mod's preludes, a module loaded
// again in a fresh runtime) compiles it once. A goja.Program is
// immutable and safe to run in several runtimes.
var programs sync.Map // key{name, src} -> *goja.Program

type progKey struct{ name, src string }

// Program compiles src once.
func Program(name, src string) (*goja.Program, error) {
	k := progKey{name, src}
	if p, ok := programs.Load(k); ok {
		return p.(*goja.Program), nil
	}
	p, err := goja.Compile(name, src, false)
	if err != nil {
		return nil, err
	}
	programs.Store(k, p)
	return p, nil
}

// RunCached is vm.RunScript with the compiled program cached.
func RunCached(vm *goja.Runtime, name, src string) (goja.Value, error) {
	p, err := Program(name, src)
	if err != nil {
		return nil, err
	}
	return vm.RunProgram(p)
}
