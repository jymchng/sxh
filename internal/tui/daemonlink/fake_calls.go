package daemonlink

import (
	"encoding/json"
	"fmt"
)

// FakeHandler answers one FakeLink.Call: it receives the params as sent
// and returns the result value (marshalled to JSON and decoded into the
// caller's result, like the wire) or an error.
type FakeHandler func(params any) (any, error)

// Handle scripts the answer of Call for method (nil removes it). Methods
// without a handler fail with "method not found", like an older daemon.
func (f *FakeLink) Handle(method string, h FakeHandler) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.handlers == nil {
		f.handlers = map[string]FakeHandler{}
	}
	if h == nil {
		delete(f.handlers, method)
		return
	}
	f.handlers[method] = h
}

// Respond scripts a fixed result for method.
func (f *FakeLink) Respond(method string, result any) {
	f.Handle(method, func(any) (any, error) { return result, nil })
}

func (f *FakeLink) handler(method string) FakeHandler {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.handlers[method]
}

// answer runs h and decodes its value into result through JSON.
func answer(h FakeHandler, params, result any) error {
	v, err := h(params)
	if err != nil {
		return err
	}
	if result == nil || v == nil {
		return nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("fake: marshal result: %w", err)
	}
	return json.Unmarshal(raw, result)
}

// Params decodes the params of a recorded call into v (tests).
func Params(c FakeCall, v any) error {
	if len(c.Args) == 0 {
		return fmt.Errorf("fake: call %s has no params", c.Method)
	}
	raw, err := json.Marshal(c.Args[0])
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}
