package host

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/jsrt"
)

var ordered = struct {
	sync.Mutex
	list []string
}{}

func init() {
	RegisterNoun(NounFunc{N: "ordtest", M: []Method{
		// put sleeps less for later calls, so calls run side by side
		// would land in reverse.
		{Name: "put", Event: EventSame, InOrder: true, Call: func(c *Call) (Value, error) {
			n, _ := c.Input.(float64)
			time.Sleep(time.Duration(10-n) * 3 * time.Millisecond)
			ordered.Lock()
			ordered.list = append(ordered.list, fmt.Sprint(n))
			ordered.Unlock()
			return jsrt.Undefined{}, nil
		}},
	}})
}

// TestInOrderCalls: a mod's InOrder calls it does not await take effect
// in call order, though each would finish sooner than the one before.
func TestInOrderCalls(t *testing.T) {
	s := &sink{}
	h := newHost(t, s)
	dir := t.TempDir()
	user := writeMod(t, dir, "user", "register.ts", `
export function register(on) {
  on('command.run', async ($, e, next) => {
    const all = []
    for (let i = 0; i < 10; i++) all.push($.ordtest.put(i))
    await Promise.all(all)
    return { text: 'ok' }
  })
}`)
	load(t, h, user)
	ordered.Lock()
	ordered.list = nil
	ordered.Unlock()
	r, err := h.Dispatch(context.Background(), Event{Name: "command.run", Input: map[string]any{"command": "c"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := jsrt.StringField(r, "text"); got != "ok" {
		t.Fatalf("text = %q (%s)", got, s.all())
	}
	ordered.Lock()
	got := strings.Join(ordered.list, " ")
	ordered.Unlock()
	if got != "0 1 2 3 4 5 6 7 8 9" {
		t.Fatalf("order = %q", got)
	}
}
