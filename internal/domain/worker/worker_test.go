package worker

import (
	"testing"
	"time"
)

const hexDigits = "0123456789abcdef0123456789abcdef01234567"

func TestWorkerLifecycleAndAssignment(t *testing.T) {
	w := New("embedded")
	if w.Status != Starting {
		t.Fatalf("new worker status = %s", w.Status)
	}
	if err := w.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if err := w.Transition(Idle); err != nil {
		t.Fatal(err)
	}
	w.Heartbeat()
	if w.LastHeartbeat == nil || time.Since(*w.LastHeartbeat) > time.Second {
		t.Fatal("heartbeat not recorded")
	}
	exe := "exe_" + hexDigits
	if err := w.Assign(exe); err != nil {
		t.Fatalf("assign: %v", err)
	}
	if w.Status != Busy || w.CurrentExecution != exe {
		t.Fatalf("assignment wrong: %s %s", w.Status, w.CurrentExecution)
	}
	if err := w.Assign("exe_other"); err == nil {
		t.Fatal("double assignment must fail")
	}
	if err := w.Release(); err != nil {
		t.Fatalf("release: %v", err)
	}
	if w.Status != Idle || w.CurrentExecution != "" {
		t.Fatal("release must clear execution")
	}
	if err := w.Release(); err == nil {
		t.Fatal("releasing an idle worker must fail")
	}
}

func TestWorkerTerminalAndInvalid(t *testing.T) {
	cases := []struct{ from, to Status }{
		{Starting, Stopped}, {Idle, Stopped}, {Idle, Starting},
		{Busy, Busy}, {Stopping, Idle}, {Stopped, Idle}, {Failed, Idle},
	}
	for _, c := range cases {
		w := &Worker{ID: validWorkerID(), Type: "embedded", Status: c.from}
		if err := w.Transition(c.to); err == nil {
			t.Fatalf("%s -> %s must be invalid", c.from, c.to)
		}
	}
	w := &Worker{ID: validWorkerID(), Type: "embedded", Status: Busy}
	if err := w.Transition(Failed); err != nil {
		t.Fatal(err)
	}
	if w.CurrentExecution != "" || !w.Status.Terminal() {
		t.Fatal("terminal transition must clear execution")
	}
}

func TestWorkerValidationAndParsing(t *testing.T) {
	w := New("process")
	w.ID = "bad"
	if err := w.Validate(); err == nil {
		t.Fatal("bad id must fail")
	}
	w.ID = validWorkerID()
	w.Type = ""
	if err := w.Validate(); err == nil {
		t.Fatal("empty type must fail")
	}
	for _, st := range []Status{Starting, Idle, Busy, Stopping, Stopped, Failed} {
		got, err := ParseStatus(st.String())
		if err != nil || got != st {
			t.Fatalf("ParseStatus(%s) = %v, %v", st, got, err)
		}
	}
	if _, err := ParseStatus("bogus"); err == nil {
		t.Fatal("expected error")
	}
	_ = TransitionsFrom(Idle)
	if Idle.String() != "IDLE" {
		t.Fatal("status rendering")
	}
}

func validWorkerID() string { return "wrk_" + hexDigits }
