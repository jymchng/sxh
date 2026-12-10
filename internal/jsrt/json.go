package jsrt

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"

	"github.com/dop251/goja"
)

// Stringify is JSON.stringify(v) in vm: "" for undefined (a function, a
// symbol or undefined itself).
func Stringify(vm *goja.Runtime, v goja.Value) (string, error) {
	js, _ := goja.AssertFunction(vm.Get("JSON").ToObject(vm).Get("stringify"))
	out, err := js(goja.Undefined(), v)
	if err != nil {
		return "", err
	}
	if out == nil || goja.IsUndefined(out) {
		return "", nil
	}
	return out.String(), nil
}

// Parse is JSON.parse(s) in vm.
func Parse(vm *goja.Runtime, s string) (goja.Value, error) {
	js, _ := goja.AssertFunction(vm.Get("JSON").ToObject(vm).Get("parse"))
	return js(goja.Undefined(), vm.ToValue(s))
}

// MaxDepth is how deep plain data may nest when it crosses between
// environments (Claude Code: "is not plain data: nesting deeper than
// 28000 levels").
const MaxDepth = 28000

// ErrNotPlain is returned for a value that is not plain data.
type ErrNotPlain struct{ Reason string }

func (e *ErrNotPlain) Error() string { return "is not plain data: " + e.Reason }

// Export converts a JavaScript value to plain Go data: nil (null),
// Undefined{} (undefined), bool, float64, string, []any and
// map[string]any (in key order kept by Object). Functions, symbols and
// cycles are refused; a Date is its ISO string, as JSON makes it.
func Export(vm *goja.Runtime, v goja.Value) (any, error) {
	return ExportWith(vm, v, nil)
}

// ExportWith is Export where onFunc, when set, stands in for each
// function met (a handle the host keeps), instead of refusing it.
func ExportWith(vm *goja.Runtime, v goja.Value, onFunc func(fn *goja.Object) any) (any, error) {
	x := &exporter{vm: vm, seen: map[*goja.Object]bool{}, onFunc: onFunc}
	return x.export(v, 0)
}

type exporter struct {
	vm     *goja.Runtime
	seen   map[*goja.Object]bool
	onFunc func(fn *goja.Object) any
}

// Undefined is JavaScript's undefined in exported data (a field set to
// undefined, an array hole). JSON leaves it out.
type Undefined struct{}

// MarshalJSON writes null (inside arrays, as JSON.stringify does).
func (Undefined) MarshalJSON() ([]byte, error) { return []byte("null"), nil }

// Object is an exported object with its key order kept.
type Object struct {
	Keys   []string
	Values map[string]any
}

// Get returns a key's value.
func (o *Object) Get(k string) (any, bool) {
	if o == nil {
		return nil, false
	}
	v, ok := o.Values[k]
	return v, ok
}

// Set sets a key, appending it when new.
func (o *Object) Set(k string, v any) {
	if o.Values == nil {
		o.Values = map[string]any{}
	}
	if _, ok := o.Values[k]; !ok {
		o.Keys = append(o.Keys, k)
	}
	o.Values[k] = v
}

// Delete removes a key.
func (o *Object) Delete(k string) {
	if _, ok := o.Values[k]; !ok {
		return
	}
	delete(o.Values, k)
	for i, key := range o.Keys {
		if key == k {
			o.Keys = append(o.Keys[:i:i], o.Keys[i+1:]...)
			break
		}
	}
}

// Clone copies the object one level deep.
func (o *Object) Clone() *Object {
	c := &Object{Keys: append([]string(nil), o.Keys...), Values: make(map[string]any, len(o.Values))}
	for k, v := range o.Values {
		c.Values[k] = v
	}
	return c
}

// MarshalJSON writes the object in key order, leaving undefined out.
func (o *Object) MarshalJSON() ([]byte, error) {
	if o == nil {
		return []byte("null"), nil
	}
	b := []byte{'{'}
	first := true
	for _, k := range o.Keys {
		v := o.Values[k]
		if _, u := v.(Undefined); u {
			continue
		}
		if !first {
			b = append(b, ',')
		}
		first = false
		kb, _ := json.Marshal(k)
		b = append(b, kb...)
		b = append(b, ':')
		vb, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		b = append(b, vb...)
	}
	return append(b, '}'), nil
}

func (x *exporter) export(v goja.Value, depth int) (any, error) {
	seen := x.seen
	if depth > MaxDepth {
		return nil, &ErrNotPlain{fmt.Sprintf("nesting deeper than %d levels", MaxDepth)}
	}
	if v == nil || goja.IsUndefined(v) {
		return Undefined{}, nil
	}
	if goja.IsNull(v) {
		return nil, nil
	}
	o, ok := v.(*goja.Object)
	if !ok {
		if _, isSym := v.(*goja.Symbol); isSym {
			return nil, &ErrNotPlain{"a symbol"}
		}
		switch p := v.Export().(type) {
		case bool:
			return p, nil
		case string:
			return p, nil
		case int64:
			return float64(p), nil
		case float64:
			return p, nil
		default:
			return nil, &ErrNotPlain{"a " + v.ExportType().String()}
		}
	}
	if _, isFn := goja.AssertFunction(o); isFn {
		if x.onFunc != nil {
			return x.onFunc(o), nil
		}
		return nil, &ErrNotPlain{"a function"}
	}
	if seen[o] {
		return nil, &ErrNotPlain{"a cycle"}
	}
	switch o.ClassName() {
	case "Date":
		if f, ok := goja.AssertFunction(o.Get("toISOString")); ok {
			s, err := f(o)
			if err != nil {
				return nil, err
			}
			return s.String(), nil
		}
	case "RegExp":
		return &RegExp{Source: o.Get("source").String(), Flags: o.Get("flags").String()}, nil
	case "String", "Number", "Boolean":
		if f, ok := goja.AssertFunction(o.Get("valueOf")); ok {
			p, err := f(o)
			if err != nil {
				return nil, err
			}
			return x.export(p, depth+1)
		}
	}
	seen[o] = true
	defer delete(seen, o)
	if o.ClassName() == "Array" {
		n := int(o.Get("length").ToInteger())
		out := make([]any, n)
		for i := 0; i < n; i++ {
			e, err := x.export(o.Get(strconv.Itoa(i)), depth+1)
			if err != nil {
				return nil, err
			}
			out[i] = e
		}
		return out, nil
	}
	if tj := o.Get("toJSON"); tj != nil {
		if f, ok := goja.AssertFunction(tj); ok {
			r, err := f(o)
			if err != nil {
				return nil, err
			}
			return x.export(r, depth+1)
		}
	}
	keys := o.Keys()
	out := &Object{Keys: make([]string, 0, len(keys)), Values: make(map[string]any, len(keys))}
	for _, k := range keys {
		e, err := x.export(o.Get(k), depth+1)
		if err != nil {
			return nil, err
		}
		out.Keys = append(out.Keys, k)
		out.Values[k] = e
	}
	return out, nil
}

// RegExp is an exported RegExp (only matchers keep one; JSON writes {}).
type RegExp struct {
	Source string
	Flags  string
}

// MarshalJSON writes {} as JSON.stringify does.
func (*RegExp) MarshalJSON() ([]byte, error) { return []byte("{}"), nil }

// Import builds a JavaScript value from plain Go data (Export's output,
// or JSON-decoded data). Objects and arrays are made fresh in vm; with
// freeze they are frozen to every depth.
func Import(vm *goja.Runtime, v any, freeze bool) goja.Value {
	return ImportWith(vm, v, freeze, nil)
}

// ImportWith is Import where other, when set, is asked first for each
// value of a type Import does not know (a handle of the caller's, such
// as another mod's function).
func ImportWith(vm *goja.Runtime, v any, freeze bool, other func(v any) (goja.Value, bool)) goja.Value {
	switch x := v.(type) {
	case nil:
		return goja.Null()
	case Undefined:
		return goja.Undefined()
	case goja.Value:
		return x
	case bool, string:
		return vm.ToValue(x)
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1<<53 {
			return vm.ToValue(int64(x))
		}
		return vm.ToValue(x)
	case int:
		return vm.ToValue(int64(x))
	case int64:
		return vm.ToValue(x)
	case json.Number:
		f, _ := x.Float64()
		return ImportWith(vm, f, freeze, other)
	case json.RawMessage:
		var d any
		if err := json.Unmarshal(x, &d); err != nil {
			return goja.Undefined()
		}
		return ImportWith(vm, d, freeze, other)
	case *RegExp:
		r, err := vm.New(vm.Get("RegExp"), vm.ToValue(x.Source), vm.ToValue(x.Flags))
		if err != nil {
			return goja.Undefined()
		}
		return r
	case []any:
		items := make([]any, len(x))
		for i, e := range x {
			items[i] = ImportWith(vm, e, freeze, other)
		}
		a := vm.NewArray(items...)
		if freeze {
			Freeze(vm, a)
		}
		return a
	case []string:
		items := make([]any, len(x))
		for i, e := range x {
			items[i] = e
		}
		return ImportWith(vm, items, freeze, other)
	case *Object:
		o := vm.NewObject()
		for _, k := range x.Keys {
			_ = o.Set(k, ImportWith(vm, x.Values[k], freeze, other))
		}
		if freeze {
			Freeze(vm, o)
		}
		return o
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		o := vm.NewObject()
		for _, k := range keys {
			_ = o.Set(k, ImportWith(vm, x[k], freeze, other))
		}
		if freeze {
			Freeze(vm, o)
		}
		return o
	default:
		if other != nil {
			if gv, ok := other(x); ok {
				return gv
			}
		}
		b, err := json.Marshal(x)
		if err != nil {
			return vm.ToValue(x)
		}
		return ImportWith(vm, json.RawMessage(b), freeze, other)
	}
}

// Freeze calls Object.freeze on o.
func Freeze(vm *goja.Runtime, o *goja.Object) {
	f, _ := goja.AssertFunction(vm.Get("Object").ToObject(vm).Get("freeze"))
	_, _ = f(goja.Undefined(), o)
}

// Plain converts exported data to the generic JSON shape (map[string]any,
// []any, float64, string, bool, nil), dropping undefined fields, for code
// that does not care about key order.
func Plain(v any) any {
	switch x := v.(type) {
	case *Object:
		m := make(map[string]any, len(x.Keys))
		for _, k := range x.Keys {
			if _, u := x.Values[k].(Undefined); u {
				continue
			}
			m[k] = Plain(x.Values[k])
		}
		return m
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			if _, u := e.(Undefined); u {
				out[i] = nil
				continue
			}
			out[i] = Plain(e)
		}
		return out
	case Undefined:
		return nil
	case *RegExp:
		return map[string]any{}
	default:
		return v
	}
}

// FromJSON decodes JSON text into exported data with key order kept.
func FromJSON(b []byte) (any, error) {
	dec := json.NewDecoder(bytesReader(b))
	dec.UseNumber()
	v, err := decodeOrdered(dec)
	if err != nil {
		return nil, err
	}
	return v, nil
}
