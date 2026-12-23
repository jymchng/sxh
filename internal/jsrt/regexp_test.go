package jsrt

import (
	"context"
	"testing"
	"time"

	"github.com/dop251/goja"
)

// A regular expression that backtracks without end ends at RegexpLimit,
// and the watchdog that fired meanwhile stops a script that catches the
// error and tries again.
func TestGuardStopsABacktrackingRegexp(t *testing.T) {
	vm := goja.New()
	loop := NewLoop(context.Background(), vm, 0)
	done := make(chan error, 1)
	go func() {
		done <- loop.Guard(50*time.Millisecond, func() error {
			_, err := vm.RunString(`for (;;) { try { /^(?=(a+)+$)/.test("a".repeat(40) + "b") } catch (e) {} }`)
			return err
		})
	}()
	select {
	case err := <-done:
		if !IsInterrupt(err) {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(12 * RegexpLimit):
		t.Fatal("the expression still runs")
	}
	if v := run(t, vm, `/^(?=(a+)b)/.exec("aab")[1]`); v.String() != "aa" {
		t.Fatalf("a normal match = %v", v)
	}
}
