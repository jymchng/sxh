package jsrt

import (
	"errors"
	"strings"

	"github.com/dop251/goja"
)

// ErrorText is Claude Code's error text for a thrown value: "Name:
// message" and up to five "at" lines of its stack.
func ErrorText(v goja.Value) string {
	name, msg := "Error", ""
	stack := ""
	if o, ok := v.(*goja.Object); ok && o != nil {
		if n := o.Get("name"); n != nil && !goja.IsUndefined(n) {
			name = n.String()
		}
		if m := o.Get("message"); m != nil && !goja.IsUndefined(m) {
			msg = m.String()
		}
		if s := o.Get("stack"); s != nil && !goja.IsUndefined(s) {
			stack = s.String()
		}
	} else if v != nil {
		msg = v.String()
	}
	out := name
	if msg != "" {
		out = name + ": " + msg
	}
	n := 0
	for _, line := range strings.Split(stack, "\n") {
		if n >= 5 {
			break
		}
		if strings.HasPrefix(strings.TrimLeft(line, " \t"), "at ") {
			out += "\n" + line
			n++
		}
	}
	return strings.TrimSpace(out)
}

// ErrorLine is ErrorText's first line: "Name: message".
func ErrorLine(v goja.Value) string {
	s := ErrorText(v)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// SyntaxMessage is a compile error's message without goja's position
// prefix where it has one.
func SyntaxMessage(err error) string {
	var ce *goja.CompilerSyntaxError
	if errors.As(err, &ce) {
		return ce.Message
	}
	return err.Error()
}

// ErrValue is the JavaScript value an error stands for: a thrown
// exception's value, else the error's text as a string.
func ErrValue(vm *goja.Runtime, err error) goja.Value {
	var ex *goja.Exception
	if errors.As(err, &ex) {
		return ex.Value()
	}
	return vm.ToValue(err.Error())
}

// IsInterrupt reports whether err is a watchdog or host interrupt.
func IsInterrupt(err error) bool {
	var ie *goja.InterruptedError
	return errors.As(err, &ie)
}

// NewError makes an Error object (name other than "Error" set on it).
func NewError(vm *goja.Runtime, name, msg string) *goja.Object {
	ctorName := "Error"
	switch name {
	case "TypeError", "RangeError", "SyntaxError", "ReferenceError", "EvalError", "URIError":
		ctorName = name
	}
	ctor := vm.Get(ctorName)
	o, err := vm.New(ctor, vm.ToValue(msg))
	if err != nil {
		o = vm.NewObject()
		_ = o.Set("message", msg)
	}
	if name != "" && name != ctorName {
		_ = o.Set("name", name)
	}
	return o
}

// Throw panics with an Error, which goja throws into the calling script.
func Throw(vm *goja.Runtime, name, msg string) {
	panic(vm.ToValue(NewError(vm, name, msg)))
}
