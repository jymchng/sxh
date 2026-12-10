package nouns

import (
	"context"
	"errors"

	"github.com/sxh-io/sxh/internal/mods/events"
)

// The area-3 methods of Backend for the edge tests' fake.

var errFake = errors.New("fake backend")

func (b *fakeBackend) ModsAppend(context.Context, string, events.AppendRow) (string, error) {
	return "", errFake
}

func (b *fakeBackend) ModsAgentCall(context.Context, string, string, string, string, any) (events.CallResult, error) {
	return events.CallResult{}, errFake
}

func (b *fakeBackend) ModsLoadPlan(context.Context, string, []map[string]any) (events.LoadPlan, error) {
	return events.LoadPlan{}, errFake
}

func (b *fakeBackend) ModsBranch(context.Context, string, string) (string, error) {
	return "", errFake
}

func (b *fakeBackend) ModsAgentRegister(context.Context, string, string, map[string]any) (string, func(), error) {
	return "", nil, errFake
}
