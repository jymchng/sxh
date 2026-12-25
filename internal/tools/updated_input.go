package tools

import (
	"context"
	"encoding/json"
	"sync"
)

// Updated input (Claude Code's updatedInput): the one who approves a
// permission prompt may replace the call's input (permission.approve
// {updated_input}, a permission prompt tool's {"behavior": "allow",
// "updatedInput": …}). The executor puts a holder in the context of
// the permission check; the permissions service fills it when the
// decision carries an input, and the tool then runs with that input.

type inputHolderKey struct{}

type inputHolder struct {
	mu    sync.Mutex
	input json.RawMessage
}

// withInputHolder returns ctx with an empty holder.
func withInputHolder(ctx context.Context) (context.Context, *inputHolder) {
	h := &inputHolder{}
	return context.WithValue(ctx, inputHolderKey{}, h), h
}

// SetUpdatedInput records the input an approval replaced the call's
// input with. It does nothing outside a permission check or for a value
// that is not a JSON object.
func SetUpdatedInput(ctx context.Context, input json.RawMessage) {
	h, _ := ctx.Value(inputHolderKey{}).(*inputHolder)
	if h == nil || !IsJSONObject(input) {
		return
	}
	h.mu.Lock()
	h.input = append(json.RawMessage(nil), input...)
	h.mu.Unlock()
}

// WithUpdatedInputHolder returns ctx with an empty holder and a function
// that reads the input an approval replaced (nil when none): for a
// permission check made outside the executor.
func WithUpdatedInputHolder(ctx context.Context) (context.Context, func() json.RawMessage) {
	ctx, h := withInputHolder(ctx)
	return ctx, h.get
}

func (h *inputHolder) get() json.RawMessage {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.input
}

// InputComparer is implemented by a tool that can tell whether two
// inputs do the same (Claude Code's inputsEquivalent). When a person
// approves a call with another input, the executor asks it: an input
// that does something else makes the call's CallContext.UserModified.
type InputComparer interface {
	InputsEquivalent(ctx context.Context, a, b json.RawMessage) bool
}

// IsJSONObject reports whether raw is a JSON object.
func IsJSONObject(raw json.RawMessage) bool {
	var m map[string]json.RawMessage
	return len(raw) > 0 && json.Unmarshal(raw, &m) == nil && m != nil
}
