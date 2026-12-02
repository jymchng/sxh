package registry

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/actor/lifecycle"
)

func TestRegisterLookupRemove(t *testing.T) {
	r := New()
	if err := r.Register("a", "session"); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := r.Register("a", "session"); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate = %v", err)
	}
	rec, err := r.Lookup("a")
	if err != nil || rec.Kind != "session" || rec.State != lifecycle.Created {
		t.Fatalf("lookup = %+v, %v", rec, err)
	}
	if _, err := r.Lookup("zzz"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing lookup = %v", err)
	}
	r.Remove("a")
	if err := r.Register("a", "worker"); err != nil {
		t.Fatalf("re-register after remove: %v", err)
	}
	if r.Size() != 1 {
		t.Fatalf("size = %d", r.Size())
	}
}

func TestUpdateAndSetState(t *testing.T) {
	r := New()
	_ = r.Register("a", "kind")
	err := r.Update("a", func(rec Record) Record {
		rec.RestartCount = 2
		rec.LastError = "boom"
		return rec
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	r.SetState("a", lifecycle.Failed)
	rec, _ := r.Lookup("a")
	if rec.RestartCount != 2 || rec.LastError != "boom" || rec.State != lifecycle.Failed {
		t.Fatalf("record = %+v", rec)
	}
	if rec.StoppedAt == nil {
		t.Fatal("terminal state must set StoppedAt")
	}
	if err := r.Update("ghost", func(rec Record) Record { return rec }); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update missing = %v", err)
	}
	// Zero-record update is a no-op.
	_ = r.Update("a", func(rec Record) Record { return Record{} })
	_ = r.Update("a", func(rec Record) Record { rec.State = lifecycle.Stopped; return rec })
	r.Remove("a")
}

func TestListSorted(t *testing.T) {
	r := New()
	for _, id := range []string{"c", "a", "b"} {
		_ = r.Register(id, "k")
	}
	recs := r.List()
	if len(recs) != 3 || recs[0].ID != "a" || recs[2].ID != "c" {
		t.Fatalf("list = %v", recs)
	}
}

func TestConcurrentAccess(t *testing.T) {
	r := New()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			id := string(rune('a' + n%4))
			_ = r.Register(id, "k")
			_, _ = r.Lookup(id)
			_ = r.Update(id, func(rec Record) Record { rec.RestartCount++; return rec })
			r.SetState(id, lifecycle.Running)
			r.List()
		}(i)
	}
	wg.Wait()
	if r.Size() != 4 {
		t.Fatalf("size = %d, want 4", r.Size())
	}
}

func TestLastRestartTimestamp(t *testing.T) {
	r := New()
	_ = r.Register("a", "k")
	now := time.Now().UTC()
	_ = r.Update("a", func(rec Record) Record { rec.LastRestart = &now; return rec })
	rec, _ := r.Lookup("a")
	if rec.LastRestart == nil || !rec.LastRestart.Equal(now) {
		t.Fatalf("last restart = %v", rec.LastRestart)
	}
}
