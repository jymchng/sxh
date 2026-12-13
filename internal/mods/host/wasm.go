package host

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/dop251/goja"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"

	"github.com/sxh-io/sxh/internal/jsrt"
)

// $.wasm.compile and the `WebAssembly` global of a hooks module (Claude
// Code 2.1.346: claude-code.d.ts `wasm`, and the worker's own shim in the
// bundle, "const compiled = new WeakSet()").
//
// A module that calls $.wasm.compile has a `WebAssembly` global, the
// standard API less every other way to compile: `new
// WebAssembly.Module` and `WebAssembly.compile` throw, and
// `WebAssembly.instantiate` takes only a module that $.wasm.compile
// answered. Any other module has no such global. The engine supplies no
// imports (no WASI): a module reaches what the mod hands it.
//
// goja has no WebAssembly, so the modules run on wazero. Function
// imports and function, memory and global exports are supported;
// a memory, table, global or tag import is a LinkError (wazero's host
// modules export functions only).
// `WebAssembly.promising` and `WebAssembly.Suspending` work as the
// JavaScript Promise Integration does: the export runs on a goroutine
// of its own while the mod's loop serves its imports, so nothing runs
// beside the mod's JavaScript.

// WasmMaxBytes is the most a binary may hold (64 MiB).
const WasmMaxBytes = 64 << 20

const (
	wasmTakes   = "$.wasm.compile takes a literal path, or bytes as an ArrayBuffer or a view of one"
	wasmLiteral = "$.wasm.compile takes a string literal naming a .wasm file of the plugin's own, so the files a module compiles can be listed, or bytes"
	wasmShared  = "the module declares a shared memory, which no hooks module may hold"
)

func init() {
	RegisterNoun(NounFunc{N: "wasm", M: []Method{
		{Name: "compile", Event: EventSame, Input: wasmInput, Call: wasmCore, native: wasmMember},
	}})
	RegisterEvent(EventSpec{Name: "wasm.compile", Kind: OpEvent, Pinned: []string{"path"}})
}

// wasmInput builds wasm.compile's e ({ path?, base64 }) from what the
// member passed: { path } for a literal, { base64 } for bytes.
func wasmInput(c *Call) (Value, error) {
	var a Value
	if len(c.Args) > 0 {
		a = c.Args[0]
	}
	if b, ok := jsrt.Field(a, "base64"); ok {
		s, _ := b.(string)
		return jsrt.NewObject("base64", s), nil
	}
	p := jsrt.StringField(a, "path")
	if p == "" {
		return nil, &Failed{Text: c.Mod.Name + ": " + wasmTakes}
	}
	switch {
	case !strings.HasPrefix(p, "./") && !strings.HasPrefix(p, "../"):
		return nil, &Failed{Text: fmt.Sprintf("%s: $.wasm.compile's path %q is not relative: spell it from this file (\"./engine.wasm\")", c.Mod.Name, p)}
	case !strings.HasSuffix(p, ".wasm"):
		return nil, &Failed{Text: fmt.Sprintf("%s: $.wasm.compile's path %q does not end in .wasm", c.Mod.Name, p)}
	}
	// No file is read but those the module's literals name: the scan
	// listed each, resolved from the file that calls.
	root := filepath.Clean(c.Mod.Root)
	abs := ""
	if c.mod != nil && c.mod.report != nil && c.mod.bundle != nil {
		r := c.mod.report
		for _, src := range c.mod.bundle.Files {
			if cand := filepath.Join(filepath.Dir(src), filepath.FromSlash(p)); slices.Contains(r.WasmFiles, cand) {
				abs = cand
				break
			}
		}
		if abs == "" {
			return nil, &Failed{Text: c.Mod.Name + ": $.wasm.compile refused: a path is a string literal in the call itself, and its hooks module names no such file that way (host rule)"}
		}
	} else {
		abs = filepath.Join(root, "hooks", filepath.FromSlash(p))
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, &Failed{Text: fmt.Sprintf("%s: $.wasm.compile's path %q leaves the plugin's folder", c.Mod.Name, p)}
	}
	st, err := os.Stat(abs)
	if err != nil || !st.Mode().IsRegular() {
		return nil, &Failed{Text: fmt.Sprintf("%s: $.wasm.compile: %s: the plugin holds no such file", c.Mod.Name, filepath.ToSlash(rel))}
	}
	if st.Size() > WasmMaxBytes {
		return nil, &Failed{Text: c.Mod.Name + ": $.wasm.compile takes at most 64 MiB"}
	}
	b, err := os.ReadFile(abs)
	if err != nil {
		return nil, &Failed{Text: fmt.Sprintf("%s: $.wasm.compile: %s: %v", c.Mod.Name, filepath.ToSlash(rel), err)}
	}
	return jsrt.NewObject("path", filepath.ToSlash(rel), "base64", base64.StdEncoding.EncodeToString(b)), nil
}

// wasmCore is the bottom of wasm.compile: the bytes as the hooks left
// them (WasmBytes). Text that does not decode, or holds more than
// 64 MiB, fails the call.
func wasmCore(c *Call) (Value, error) {
	s, ok := jsrt.Field(c.Input, "base64")
	text, isStr := s.(string)
	if !ok || !isStr {
		return nil, errors.New("takes base64")
	}
	b, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return nil, errors.New("takes base64")
	}
	if len(b) > WasmMaxBytes {
		return nil, errors.New("takes at most 64 MiB")
	}
	return jsrt.NewObject("base64", text), nil
}

// wasmMember wraps the member in the mod: bytes go down as base64, and
// what comes back is compiled into a WebAssembly.Module.
func wasmMember(m *Mod, call goja.Value) goja.Value {
	vm := m.vm
	inner, _ := goja.AssertFunction(call)
	return vm.ToValue(func(fc goja.FunctionCall) goja.Value {
		src := fc.Argument(0)
		arg := vm.NewObject()
		if s, ok := src.Export().(string); ok {
			// Bytes may pass only where the scan saw them passed; a
			// string is a path, and only a literal the scan listed.
			_ = arg.Set("path", s)
		} else {
			b, ok := wasmBytesOf(src)
			if !ok {
				return m.rejectedWith(jsrt.NewError(vm, "TypeError", wasmTakes))
			}
			if len(b) > WasmMaxBytes {
				return m.rejectedWith(jsrt.NewError(vm, "RangeError", "$.wasm.compile takes at most 64 MiB"))
			}
			if r := m.report; r != nil && !r.WasmBytes {
				return m.rejected(m.info.Name + ": $.wasm.compile refused: its hooks module passes bytes in no $.wasm.compile call (host rule)")
			}
			// Copied as the call is made.
			_ = arg.Set("base64", base64.StdEncoding.EncodeToString(b))
		}
		res, err := inner(goja.Undefined(), arg)
		if err != nil {
			return m.rejectedWith(jsrt.ErrValue(vm, err))
		}
		p, resolve, reject := vm.NewPromise()
		m.observe(res, func(v goja.Value) {
			text := ""
			if o, ok := v.(*goja.Object); ok {
				if b := o.Get("base64"); b != nil {
					text = b.String()
				}
			}
			bin, err := base64.StdEncoding.DecodeString(text)
			if err != nil {
				m.loop.Settle(reject, m.newError(m.info.Name+": $.wasm.compile: takes base64"))
				return
			}
			env := m.wasmEnv()
			mod, cerr := env.compile(bin)
			if cerr != nil {
				m.loop.Settle(reject, env.newErr("CompileError", cerr.Error()))
				return
			}
			m.loop.Settle(resolve, mod)
		}, func(reason goja.Value) { m.loop.Settle(reject, reason) })
		return vm.ToValue(p)
	})
}

func (m *Mod) rejectedWith(v goja.Value) goja.Value {
	p, _, reject := m.vm.NewPromise()
	m.loop.Settle(reject, v)
	return m.vm.ToValue(p)
}

// wasmBytesOf reads an ArrayBuffer or a view of one.
func wasmBytesOf(v goja.Value) ([]byte, bool) {
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return nil, false
	}
	if ab, ok := v.Export().(goja.ArrayBuffer); ok {
		return ab.Bytes(), true
	}
	o, ok := v.(*goja.Object)
	if !ok {
		return nil, false
	}
	buf := o.Get("buffer")
	if buf == nil {
		return nil, false
	}
	ab, ok := buf.Export().(goja.ArrayBuffer)
	if !ok {
		return nil, false
	}
	b := ab.Bytes()
	off, n := 0, len(b)
	if x := o.Get("byteOffset"); x != nil && !goja.IsUndefined(x) {
		off = int(x.ToInteger())
	}
	if x := o.Get("byteLength"); x != nil && !goja.IsUndefined(x) {
		n = int(x.ToInteger())
	}
	if off < 0 || n < 0 || off+n > len(b) {
		return nil, false
	}
	return b[off : off+n], true
}

// --- the binary's own lists -------------------------------------------

type wasmEntry struct {
	Module, Name, Kind string
}

// wasmInfo is what a binary declares: its imports and exports in
// order, its custom sections, and whether a memory is shared.
type wasmInfo struct {
	Imports, Exports []wasmEntry
	Custom           map[string][][]byte
	Shared           bool
}

var wasmKinds = []string{"function", "table", "memory", "global", "tag"}

type wasmReader struct {
	b   []byte
	pos int
	bad bool
}

func (r *wasmReader) byte() byte {
	if r.pos >= len(r.b) {
		r.bad = true
		return 0
	}
	c := r.b[r.pos]
	r.pos++
	return c
}

func (r *wasmReader) u32() uint32 {
	var v uint32
	for shift := uint(0); shift < 35; shift += 7 {
		c := r.byte()
		v |= uint32(c&0x7f) << shift
		if c&0x80 == 0 {
			return v
		}
	}
	r.bad = true
	return 0
}

func (r *wasmReader) u64skip() {
	for i := 0; i < 10; i++ {
		if r.byte()&0x80 == 0 {
			return
		}
	}
	r.bad = true
}

func (r *wasmReader) name() string {
	n := int(r.u32())
	if r.bad || n < 0 || r.pos+n > len(r.b) {
		r.bad = true
		return ""
	}
	s := string(r.b[r.pos : r.pos+n])
	r.pos += n
	return s
}

// limits reads a memory or table's limits and reports the shared flag.
func (r *wasmReader) limits() (shared bool) {
	flags := r.byte()
	skip := r.u32
	if flags&0x04 != 0 { // memory64
		r.u64skip()
		if flags&0x01 != 0 {
			r.u64skip()
		}
		return flags&0x02 != 0
	}
	skip()
	if flags&0x01 != 0 {
		skip()
	}
	return flags&0x02 != 0
}

// parseWasm lists a binary's imports, exports and custom sections. It
// checks nothing else: wazero validates the module.
func parseWasm(b []byte) wasmInfo {
	info := wasmInfo{Custom: map[string][][]byte{}}
	if len(b) < 8 || string(b[:4]) != "\x00asm" {
		return info
	}
	r := &wasmReader{b: b, pos: 8}
	for r.pos < len(b) && !r.bad {
		id := r.byte()
		size := int(r.u32())
		if r.bad || size < 0 || r.pos+size > len(b) {
			break
		}
		sec := &wasmReader{b: b[r.pos : r.pos+size]}
		r.pos += size
		switch id {
		case 0:
			n := sec.name()
			if !sec.bad {
				info.Custom[n] = append(info.Custom[n], sec.b[sec.pos:])
			}
		case 2:
			for i, n := 0, int(sec.u32()); i < n && !sec.bad; i++ {
				e := wasmEntry{Module: sec.name(), Name: sec.name()}
				kind := sec.byte()
				if int(kind) < len(wasmKinds) {
					e.Kind = wasmKinds[kind]
				}
				switch kind {
				case 0:
					sec.u32()
				case 1:
					sec.byte()
					sec.limits()
				case 2:
					info.Shared = sec.limits() || info.Shared
				case 3:
					sec.byte()
					sec.byte()
				case 4:
					sec.byte()
					sec.u32()
				default:
					sec.bad = true
				}
				if !sec.bad {
					info.Imports = append(info.Imports, e)
				}
			}
		case 5:
			for i, n := 0, int(sec.u32()); i < n && !sec.bad; i++ {
				info.Shared = sec.limits() || info.Shared
			}
		case 7:
			for i, n := 0, int(sec.u32()); i < n && !sec.bad; i++ {
				e := wasmEntry{Name: sec.name()}
				kind := sec.byte()
				sec.u32()
				if int(kind) < len(wasmKinds) {
					e.Kind = wasmKinds[kind]
				}
				if !sec.bad {
					info.Exports = append(info.Exports, e)
				}
			}
		}
	}
	return info
}

// --- the environment of one mod -----------------------------------------

// wasmCache is shared by every runtime: a binary compiles once.
var wasmCache = sync.OnceValue(wazero.NewCompilationCache)

type wasmModule struct {
	bytes []byte
	info  wasmInfo
}

// wasmExport is an exported function as the mod holds it.
type wasmExport struct {
	inst *wasmInstance
	name string
	def  api.FunctionDefinition
}

type wasmEnv struct {
	m           *Mod
	global      *goja.Object // the WebAssembly object
	errs        map[string]*goja.Object
	moduleProto *goja.Object
	memoryProto *goja.Object
	modules     map[*goja.Object]*wasmModule
	suspending  map[*goja.Object]goja.Callable
	exports     map[*goja.Object]*wasmExport
	// pending is what an import threw during a call made on the loop.
	pending goja.Value
}

type wasmInstance struct {
	env *wasmEnv
	rt  wazero.Runtime
	mod api.Module
}

// wasmEnv returns the mod's WebAssembly environment, made on first use.
// It runs on the mod's loop.
func (m *Mod) wasmEnv() *wasmEnv {
	if m.wasm != nil {
		return m.wasm
	}
	env := &wasmEnv{m: m, errs: map[string]*goja.Object{}, modules: map[*goja.Object]*wasmModule{},
		suspending: map[*goja.Object]goja.Callable{}, exports: map[*goja.Object]*wasmExport{}}
	m.wasm = env
	vm := m.vm
	h := vm.NewObject()
	_ = h.Set("errors", func(fc goja.FunctionCall) goja.Value {
		for i, n := range []string{"CompileError", "LinkError", "RuntimeError", "SuspendError"} {
			env.errs[n], _ = fc.Argument(i).(*goja.Object)
		}
		env.moduleProto, _ = fc.Argument(4).(*goja.Object)
		env.memoryProto, _ = fc.Argument(5).(*goja.Object)
		return goja.Undefined()
	})
	_ = h.Set("isModule", func(fc goja.FunctionCall) goja.Value {
		o, _ := fc.Argument(0).(*goja.Object)
		return vm.ToValue(o != nil && env.modules[o] != nil)
	})
	_ = h.Set("describe", func(fc goja.FunctionCall) goja.Value {
		wm := env.moduleOf(fc.Argument(0), "WebAssembly.Module."+fc.Argument(1).String())
		list := wm.info.Exports
		if fc.Argument(1).String() == "imports" {
			list = wm.info.Imports
		}
		out := make([]any, 0, len(list))
		for _, e := range list {
			o := map[string]any{"name": e.Name, "kind": e.Kind}
			if fc.Argument(1).String() == "imports" {
				o["module"] = e.Module
			}
			out = append(out, o)
		}
		return vm.ToValue(out)
	})
	_ = h.Set("sections", func(fc goja.FunctionCall) goja.Value {
		wm := env.moduleOf(fc.Argument(0), "WebAssembly.Module.customSections")
		var out []any
		for _, b := range wm.info.Custom[fc.Argument(1).String()] {
			out = append(out, vm.NewArrayBuffer(append([]byte(nil), b...)))
		}
		return vm.ToValue(out)
	})
	_ = h.Set("suspending", func(fc goja.FunctionCall) goja.Value {
		o, _ := fc.Argument(0).(*goja.Object)
		f, _ := goja.AssertFunction(fc.Argument(1))
		if o != nil && f != nil {
			env.suspending[o] = f
		}
		return goja.Undefined()
	})
	_ = h.Set("instantiate", func(fc goja.FunctionCall) goja.Value {
		return env.instantiate(fc.Argument(0), fc.Argument(1))
	})
	_ = h.Set("validate", func(fc goja.FunctionCall) goja.Value {
		b, ok := wasmBytesOf(fc.Argument(0))
		if !ok {
			jsrt.Throw(vm, "TypeError", "WebAssembly.validate takes an ArrayBuffer or a view of one")
		}
		if len(b) > WasmMaxBytes {
			return vm.ToValue(false)
		}
		_, err := env.compile(append([]byte(nil), b...))
		return vm.ToValue(err == nil)
	})
	_ = h.Set("promising", func(fc goja.FunctionCall) goja.Value {
		o, _ := fc.Argument(0).(*goja.Object)
		ex := env.exports[o]
		if ex == nil {
			jsrt.Throw(vm, "TypeError", "WebAssembly.promising takes a function a module exports")
		}
		return vm.ToValue(func(call goja.FunctionCall) goja.Value { return ex.inst.callPromising(ex, call.Arguments) })
	})
	_ = h.Set("memory", func(fc goja.FunctionCall) goja.Value {
		return env.standaloneMemory(fc.Argument(0), fc.Argument(1), fc.Argument(2))
	})
	v, err := jsrt.RunCached(vm, "wasm.js", wasmJS)
	if err == nil {
		if f, ok := goja.AssertFunction(v); ok {
			if g, err := f(goja.Undefined(), h); err == nil {
				env.global, _ = g.(*goja.Object)
			}
		}
	}
	return env
}

// installWasm gives the mod its `WebAssembly` global: only a module
// whose source calls $.wasm.compile has one.
func (m *Mod) installWasm() {
	if m.report == nil || !slices.Contains(m.report.Calls, "wasm.compile") {
		return
	}
	if env := m.wasmEnv(); env.global != nil {
		_ = m.vm.GlobalObject().DefineDataProperty("WebAssembly", env.global, goja.FLAG_TRUE, goja.FLAG_TRUE, goja.FLAG_FALSE)
	}
}

func (env *wasmEnv) newErr(kind, msg string) goja.Value {
	if ctor := env.errs[kind]; ctor != nil {
		if o, err := env.m.vm.New(ctor, env.m.vm.ToValue(msg)); err == nil {
			return o
		}
	}
	return jsrt.NewError(env.m.vm, "Error", msg)
}

func (env *wasmEnv) throw(kind, msg string) { panic(env.newErr(kind, msg)) }

func (env *wasmEnv) moduleOf(v goja.Value, who string) *wasmModule {
	o, _ := v.(*goja.Object)
	if o == nil || env.modules[o] == nil {
		jsrt.Throw(env.m.vm, "TypeError", who+" takes a module that $.wasm.compile answered")
	}
	return env.modules[o]
}

func wasmRuntime(ctx context.Context) wazero.Runtime {
	return wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfig().WithCompilationCache(wasmCache()).WithCloseOnContextDone(true))
}

// compile checks the bytes are a module no hooks module is refused and
// answers the WebAssembly.Module that stands for them.
func (env *wasmEnv) compile(b []byte) (*goja.Object, error) {
	info := parseWasm(b)
	if info.Shared {
		return nil, errors.New(wasmShared)
	}
	ctx := context.Background()
	rt := wasmRuntime(ctx)
	defer rt.Close(ctx)
	if _, err := rt.CompileModule(ctx, b); err != nil {
		return nil, fmt.Errorf("WebAssembly.Module(): %s", wasmErrText(err))
	}
	o := env.m.vm.NewObject()
	if env.moduleProto != nil {
		_ = o.SetPrototype(env.moduleProto)
	}
	env.modules[o] = &wasmModule{bytes: b, info: info}
	return o, nil
}

func wasmErrText(err error) string {
	s := err.Error()
	if i := strings.Index(s, "\n"); i >= 0 {
		s = s[:i]
	}
	return s
}

// instantiate is `new WebAssembly.Instance(module, imports)`: it answers
// the exports object.
func (env *wasmEnv) instantiate(module, imports goja.Value) goja.Value {
	m, vm := env.m, env.m.vm
	wm := env.moduleOf(module, "WebAssembly.Instance")
	ctx := m.ctx
	rt := wasmRuntime(ctx)
	stop := context.AfterFunc(ctx, func() { _ = rt.Close(context.Background()) })
	fail := func(kind, msg string) {
		stop()
		_ = rt.Close(context.Background())
		env.throw(kind, msg)
	}
	compiled, err := rt.CompileModule(ctx, wm.bytes)
	if err != nil {
		fail("CompileError", "WebAssembly.Module(): "+wasmErrText(err))
	}
	inst := &wasmInstance{env: env, rt: rt}
	impObj, _ := imports.(*goja.Object)
	if len(wm.info.Imports) > 0 && impObj == nil {
		stop()
		_ = rt.Close(context.Background())
		jsrt.Throw(vm, "TypeError", "WebAssembly.Instance(): Imports argument must be present and must be an object")
	}
	for i, e := range wm.info.Imports {
		if e.Kind != "function" {
			fail("LinkError", fmt.Sprintf("WebAssembly.Instance(): Import #%d %q %q: sxh takes function imports only (a %s import is not supported)", i, e.Module, e.Name, e.Kind))
		}
	}
	builders := map[string]wazero.HostModuleBuilder{}
	var order []string
	for i, def := range compiled.ImportedFunctions() {
		modName, name, _ := def.Import()
		ns, _ := impObj.Get(modName).(*goja.Object)
		if ns == nil {
			stop()
			_ = rt.Close(context.Background())
			jsrt.Throw(vm, "TypeError", fmt.Sprintf("WebAssembly.Instance(): Import #%d %q: module is not an object or function", i, modName))
		}
		v := ns.Get(name)
		fn, callable := goja.AssertFunction(v)
		susp := false
		if o, isObj := v.(*goja.Object); isObj && env.suspending[o] != nil {
			fn, callable, susp = env.suspending[o], true, true
		}
		if !callable {
			fail("LinkError", fmt.Sprintf("WebAssembly.Instance(): Import #%d %q %q: function import requires a callable", i, modName, name))
		}
		b := builders[modName]
		if b == nil {
			b = rt.NewHostModuleBuilder(modName)
			builders[modName] = b
			order = append(order, modName)
		}
		b.NewFunctionBuilder().WithGoModuleFunction(inst.hostFunc(fn, susp, def.ParamTypes(), def.ResultTypes()), def.ParamTypes(), def.ResultTypes()).Export(name)
	}
	for _, n := range order {
		if _, err := builders[n].Instantiate(ctx); err != nil {
			fail("LinkError", "WebAssembly.Instance(): "+wasmErrText(err))
		}
	}
	// The start function, when the module has one, runs here on the
	// caller's own stack.
	mod, err := rt.InstantiateModule(ctx, compiled, wazero.NewModuleConfig().WithName("").WithStartFunctions())
	if exc := env.pending; exc != nil {
		env.pending = nil
		stop()
		_ = rt.Close(context.Background())
		panic(exc)
	}
	if err != nil {
		fail("LinkError", "WebAssembly.Instance(): "+wasmErrText(err))
	}
	inst.mod = mod
	funcs := compiled.ExportedFunctions()
	exports := vm.NewObject()
	_ = exports.SetPrototype(nil)
	for _, e := range wm.info.Exports {
		var v goja.Value
		switch e.Kind {
		case "function":
			def := funcs[e.Name]
			if def == nil {
				continue
			}
			ex := &wasmExport{inst: inst, name: e.Name, def: def}
			fo := vm.ToValue(func(call goja.FunctionCall) goja.Value { return inst.callSync(ex, call.Arguments) }).(*goja.Object)
			env.exports[fo] = ex
			v = fo
		case "memory":
			if mem := mod.ExportedMemory(e.Name); mem != nil {
				v = env.memoryObject(mem)
			}
		case "global":
			if g := mod.ExportedGlobal(e.Name); g != nil {
				v = env.globalObject(g)
			}
		default:
			v = vm.NewObject() // a table or tag: held, not read
		}
		if v != nil {
			_ = exports.DefineDataProperty(e.Name, v, goja.FLAG_FALSE, goja.FLAG_FALSE, goja.FLAG_TRUE)
		}
	}
	jsrt.Freeze(vm, exports)
	return exports
}

// --- values ------------------------------------------------------------

func (env *wasmEnv) toJS(t api.ValueType, raw uint64) goja.Value {
	vm := env.m.vm
	switch t {
	case api.ValueTypeI32:
		return vm.ToValue(api.DecodeI32(raw))
	case api.ValueTypeI64:
		return vm.ToValue(big.NewInt(int64(raw)))
	case api.ValueTypeF32:
		return vm.ToValue(float64(api.DecodeF32(raw)))
	case api.ValueTypeF64:
		return vm.ToValue(api.DecodeF64(raw))
	}
	return goja.Null() // a reference: not carried
}

func wasmFromJS(t api.ValueType, v goja.Value) uint64 {
	if v == nil {
		v = goja.Undefined()
	}
	switch t {
	case api.ValueTypeI32:
		return api.EncodeI32(int32(uint32(v.ToInteger())))
	case api.ValueTypeI64:
		if b, ok := v.Export().(*big.Int); ok {
			return new(big.Int).And(b, new(big.Int).SetUint64(^uint64(0))).Uint64()
		}
		return uint64(v.ToInteger())
	case api.ValueTypeF32:
		return api.EncodeF32(float32(v.ToFloat()))
	case api.ValueTypeF64:
		return api.EncodeF64(v.ToFloat())
	}
	return 0
}

func (env *wasmEnv) args(types []api.ValueType, stack []uint64) []goja.Value {
	out := make([]goja.Value, len(types))
	for i, t := range types {
		out[i] = env.toJS(t, stack[i])
	}
	return out
}

// results writes what a JavaScript import returned as the wasm results.
func (env *wasmEnv) results(types []api.ValueType, v goja.Value) []uint64 {
	out := make([]uint64, len(types))
	switch len(types) {
	case 0:
	case 1:
		out[0] = wasmFromJS(types[0], v)
	default:
		if o, ok := v.(*goja.Object); ok {
			for i, t := range types {
				out[i] = wasmFromJS(t, o.Get(fmt.Sprint(i)))
			}
		}
	}
	return out
}

func (env *wasmEnv) returned(types []api.ValueType, stack []uint64) goja.Value {
	switch len(types) {
	case 0:
		return goja.Undefined()
	case 1:
		return env.toJS(types[0], stack[0])
	}
	return env.m.vm.ToValue(env.args(types, stack))
}

func wasmStack(params, results []api.ValueType, args []goja.Value) []uint64 {
	stack := make([]uint64, max(len(params), len(results)))
	for i, t := range params {
		var v goja.Value
		if i < len(args) {
			v = args[i]
		}
		stack[i] = wasmFromJS(t, v)
	}
	return stack
}

// --- calls -------------------------------------------------------------

// wasmAbort unwinds a wasm call whose import threw.
type wasmAbort struct{}

type wasmAsyncKey struct{}

// wasmAsync is one promising call: its export runs on a goroutine of its
// own, and the mod's loop serves the imports it calls.
type wasmAsync struct {
	req  chan *wasmHostReq
	done chan error
	// exc is what an import threw, or the promise it returned rejected
	// with.
	exc   goja.Value
	stack []uint64
}

type wasmHostReq struct {
	fn      goja.Callable
	susp    bool
	params  []api.ValueType
	results []api.ValueType
	stack   []uint64
	resp    chan wasmHostResp
}

type wasmHostResp struct {
	results []uint64
	failed  bool
}

func isThenable(v goja.Value) bool {
	o, ok := v.(*goja.Object)
	if !ok {
		return false
	}
	_, callable := goja.AssertFunction(o.Get("then"))
	return callable
}

// hostFunc is an import: the mod's function, called with the wasm
// arguments.
func (inst *wasmInstance) hostFunc(fn goja.Callable, susp bool, params, results []api.ValueType) api.GoModuleFunc {
	env := inst.env
	return func(ctx context.Context, _ api.Module, stack []uint64) {
		if a, ok := ctx.Value(wasmAsyncKey{}).(*wasmAsync); ok {
			// Under a promising export: the loop makes the call.
			r := &wasmHostReq{fn: fn, susp: susp, params: params, results: results,
				stack: append([]uint64(nil), stack[:len(params)]...), resp: make(chan wasmHostResp, 1)}
			select {
			case a.req <- r:
			case <-ctx.Done():
				panic(wasmAbort{})
			}
			select {
			case resp := <-r.resp:
				if resp.failed {
					panic(wasmAbort{})
				}
				copy(stack, resp.results)
			case <-ctx.Done():
				panic(wasmAbort{})
			}
			return
		}
		v, err := fn(goja.Undefined(), env.args(params, stack)...)
		if err != nil {
			if env.pending == nil {
				env.pending = jsrt.ErrValue(env.m.vm, err)
			}
			panic(wasmAbort{})
		}
		if susp && isThenable(v) {
			if env.pending == nil {
				env.pending = env.newErr("SuspendError", "a WebAssembly.Suspending import returned a promise outside a WebAssembly.promising export")
			}
			panic(wasmAbort{})
		}
		copy(stack, env.results(results, v))
	}
}

// callSync is an exported function called from the mod: it runs to its
// end on the mod's loop.
func (inst *wasmInstance) callSync(ex *wasmExport, args []goja.Value) goja.Value {
	env := inst.env
	f := inst.mod.ExportedFunction(ex.name)
	if f == nil {
		env.throw("RuntimeError", "the instance is closed")
	}
	stack := wasmStack(ex.def.ParamTypes(), ex.def.ResultTypes(), args)
	err := f.CallWithStack(env.m.ctx, stack)
	if exc := env.pending; exc != nil {
		env.pending = nil
		panic(exc)
	}
	if err != nil {
		env.throw("RuntimeError", wasmErrText(err))
	}
	return env.returned(ex.def.ResultTypes(), stack)
}

// callPromising is an export under WebAssembly.promising: it answers a
// promise, and a Suspending import that returns a promise suspends the
// wasm until that settles.
func (inst *wasmInstance) callPromising(ex *wasmExport, args []goja.Value) goja.Value {
	env := inst.env
	m := env.m
	p, resolve, reject := m.vm.NewPromise()
	f := inst.mod.ExportedFunction(ex.name)
	if f == nil {
		m.loop.Settle(reject, env.newErr("RuntimeError", "the instance is closed"))
		return m.vm.ToValue(p)
	}
	a := &wasmAsync{req: make(chan *wasmHostReq), done: make(chan error, 1)}
	a.stack = wasmStack(ex.def.ParamTypes(), ex.def.ResultTypes(), args)
	ctx := context.WithValue(m.ctx, wasmAsyncKey{}, a)
	go func() { a.done <- f.CallWithStack(ctx, a.stack) }()
	inst.serve(a, ex, resolve, reject)
	return m.vm.ToValue(p)
}

// serve runs on the mod's loop while the export's goroutine runs: it
// makes the import calls the wasm asks for, and returns when the export
// ended or suspended on a promise (whose settling serves on).
func (inst *wasmInstance) serve(a *wasmAsync, ex *wasmExport, resolve, reject func(any) error) {
	env := inst.env
	m := env.m
	for {
		select {
		case r := <-a.req:
			v, err := r.fn(goja.Undefined(), env.args(r.params, r.stack)...)
			if err != nil {
				a.exc = jsrt.ErrValue(m.vm, err)
				r.resp <- wasmHostResp{failed: true}
				continue
			}
			if r.susp && isThenable(v) {
				m.observe(v, func(x goja.Value) {
					r.resp <- wasmHostResp{results: env.results(r.results, x)}
					inst.serve(a, ex, resolve, reject)
				}, func(reason goja.Value) {
					a.exc = reason
					r.resp <- wasmHostResp{failed: true}
					inst.serve(a, ex, resolve, reject)
				})
				return
			}
			r.resp <- wasmHostResp{results: env.results(r.results, v)}
		case err := <-a.done:
			switch {
			case a.exc != nil:
				m.loop.Settle(reject, a.exc)
			case err != nil:
				m.loop.Settle(reject, env.newErr("RuntimeError", wasmErrText(err)))
			default:
				m.loop.Settle(resolve, env.returned(ex.def.ResultTypes(), a.stack))
			}
			return
		case <-m.ctx.Done():
			return
		}
	}
}

// --- memories and globals ---------------------------------------------

// memoryObject is an exported memory: `buffer` is the memory itself, a
// new ArrayBuffer after each grow.
func (env *wasmEnv) memoryObject(mem api.Memory) goja.Value {
	vm := env.m.vm
	o := vm.NewObject()
	if env.memoryProto != nil {
		_ = o.SetPrototype(env.memoryProto)
	}
	var buf goja.Value
	size := ^uint32(0)
	_ = o.DefineAccessorProperty("buffer", vm.ToValue(func(goja.FunctionCall) goja.Value {
		if n := mem.Size(); buf == nil || n != size {
			b, _ := mem.Read(0, n)
			buf, size = vm.ToValue(vm.NewArrayBuffer(b)), n
		}
		return buf
	}), nil, goja.FLAG_FALSE, goja.FLAG_TRUE)
	_ = o.Set("grow", func(fc goja.FunctionCall) goja.Value {
		prev, ok := mem.Grow(uint32(fc.Argument(0).ToInteger()))
		if !ok {
			jsrt.Throw(vm, "RangeError", "WebAssembly.Memory.grow(): Maximum memory size exceeded")
		}
		return vm.ToValue(prev)
	})
	return o
}

// standaloneMemory is `new WebAssembly.Memory(descriptor)`: pages the
// mod holds itself (a module cannot import it here).
func (env *wasmEnv) standaloneMemory(proto, initial, maximum goja.Value) goja.Value {
	vm := env.m.vm
	const page = 65536
	pages := initial.ToInteger()
	limit := int64(65536)
	if maximum != nil && !goja.IsUndefined(maximum) {
		limit = maximum.ToInteger()
	}
	if pages < 0 || pages > limit || limit > 65536 {
		jsrt.Throw(vm, "RangeError", "WebAssembly.Memory(): the initial size is out of range")
	}
	data := make([]byte, pages*page)
	o := vm.NewObject()
	if p, ok := proto.(*goja.Object); ok {
		_ = o.SetPrototype(p)
	}
	buf := vm.ToValue(vm.NewArrayBuffer(data))
	_ = o.DefineAccessorProperty("buffer", vm.ToValue(func(goja.FunctionCall) goja.Value { return buf }), nil, goja.FLAG_FALSE, goja.FLAG_TRUE)
	_ = o.Set("grow", func(fc goja.FunctionCall) goja.Value {
		prev := int64(len(data) / page)
		delta := fc.Argument(0).ToInteger()
		if delta < 0 || prev+delta > limit {
			jsrt.Throw(vm, "RangeError", "WebAssembly.Memory.grow(): Maximum memory size exceeded")
		}
		data = append(data, make([]byte, delta*page)...)
		buf = vm.ToValue(vm.NewArrayBuffer(data))
		return vm.ToValue(prev)
	})
	return o
}

// globalObject is an exported global: `value` reads it, and writes it
// when it is mutable.
func (env *wasmEnv) globalObject(g api.Global) goja.Value {
	vm := env.m.vm
	o := vm.NewObject()
	get := vm.ToValue(func(goja.FunctionCall) goja.Value { return env.toJS(g.Type(), g.Get()) })
	set := vm.ToValue(func(fc goja.FunctionCall) goja.Value {
		mg, ok := g.(api.MutableGlobal)
		if !ok {
			jsrt.Throw(vm, "TypeError", "WebAssembly.Global: the global is immutable")
		}
		mg.Set(wasmFromJS(g.Type(), fc.Argument(0)))
		return goja.Undefined()
	})
	_ = o.DefineAccessorProperty("value", get, set, goja.FLAG_FALSE, goja.FLAG_TRUE)
	_ = o.Set("valueOf", func(goja.FunctionCall) goja.Value { return env.toJS(g.Type(), g.Get()) })
	return o
}

// wasmJS builds the WebAssembly object over the host's helpers.
const wasmJS = `(H) => {
  const kind = (name) => {
    const E = class extends Error {
      constructor(message) { super(message); this.name = name; }
    };
    Object.defineProperty(E, 'name', { value: name });
    return E;
  };
  const CompileError = kind('CompileError');
  const LinkError = kind('LinkError');
  const RuntimeError = kind('RuntimeError');
  const SuspendError = kind('SuspendError');
  const refusal = (name) => new CompileError(name + ' does not compile here: await $.wasm.compile(source) answers the module');
  function Module(bytes) { throw refusal('new WebAssembly.Module'); }
  Module.exports = (module) => H.describe(module, 'exports');
  Module.imports = (module) => H.describe(module, 'imports');
  Module.customSections = (module, name) => H.sections(module, String(name));
  function Instance(module, imports) {
    if (new.target === undefined) throw new TypeError("WebAssembly.Instance is called with 'new'");
    Object.defineProperty(this, 'exports', { value: H.instantiate(module, imports), enumerable: true });
  }
  // Memory, never shared.
  function Memory(descriptor) {
    if (new.target === undefined) throw new TypeError("WebAssembly.Memory is called with 'new'");
    if (descriptor === null || typeof descriptor !== 'object') throw new TypeError('WebAssembly.Memory takes a descriptor object');
    if (descriptor.shared) throw new TypeError('WebAssembly.Memory is never shared in a hooks module');
    const initial = descriptor.initial !== undefined ? descriptor.initial : descriptor.minimum;
    return H.memory(new.target.prototype, initial === undefined ? 0 : initial, descriptor.maximum);
  }
  class Suspending {
    constructor(fn) {
      if (typeof fn !== 'function') throw new TypeError('WebAssembly.Suspending takes a function');
      H.suspending(this, fn);
    }
  }
  const W = {
    Module, Instance, Memory, Suspending, CompileError, LinkError, RuntimeError, SuspendError,
    async compile(bytes) { throw refusal('WebAssembly.compile'); },
    // Instantiated in the call itself, so a start function runs on the
    // caller's own stack.
    async instantiate(source, imports = undefined) {
      if (!H.isModule(source)) throw refusal('WebAssembly.instantiate over anything but a module');
      return new Instance(source, imports);
    },
    validate(bytes) { return H.validate(bytes); },
    promising(fn) { return H.promising(fn); },
  };
  Object.defineProperty(W, Symbol.toStringTag, { value: 'WebAssembly' });
  H.errors(CompileError, LinkError, RuntimeError, SuspendError, Module.prototype, Memory.prototype);
  for (const k of Object.keys(W)) {
    if (typeof W[k] === 'function') { Object.freeze(W[k]); if (W[k].prototype) Object.freeze(W[k].prototype); }
  }
  return Object.freeze(W);
}`
