package observability

import (
	"strings"
	"sync"
	"testing"
)

func TestParseLevel(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"debug", "DEBUG", false},
		{"INFO", "INFO", false},
		{"warn", "WARN", false},
		{"warning", "WARN", false},
		{"error", "ERROR", false},
		{"", "INFO", false},
		{"bogus", "", true},
	}
	for _, tc := range cases {
		lv, err := ParseLevel(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("ParseLevel(%q): expected error", tc.in)
			}
			continue
		}
		if err != nil {
			t.Fatalf("ParseLevel(%q): %v", tc.in, err)
		}
		if lv.String() != tc.want {
			t.Fatalf("ParseLevel(%q) = %s, want %s", tc.in, lv.String(), tc.want)
		}
	}
}

func TestNewLoggerFormats(t *testing.T) {
	for _, format := range []string{"json", "text", ""} {
		l, err := NewLogger("info", format)
		if err != nil {
			t.Fatalf("NewLogger(%q): %v", format, err)
		}
		if l == nil {
			t.Fatalf("NewLogger(%q): nil logger", format)
		}
	}
	if _, err := NewLogger("info", "yaml"); err == nil {
		t.Fatal("expected error for unknown format")
	}
	if _, err := NewLogger("nope", "json"); err == nil {
		t.Fatal("expected error for unknown level")
	}
	if NewNopLogger() == nil {
		t.Fatal("nil nop logger")
	}
}

func TestRegistryCountersGauges(t *testing.T) {
	r := NewRegistry()
	r.IncCounter("messages_total", "actor", "session-1")
	r.IncCounter("messages_total", "actor", "session-1")
	r.AddCounter("bytes_total", 2.5, "actor", "session-2")
	r.SetGauge("mailbox_depth", 7, "actor", "session-1")

	snap := r.Snapshot()
	if got := snap[`messages_total{actor="session-1"}`]; got != 2 {
		t.Fatalf("counter = %v, want 2", got)
	}
	if got := snap[`bytes_total{actor="session-2"}`]; got != 2.5 {
		t.Fatalf("counter = %v, want 2.5", got)
	}
	if got := snap[`mailbox_depth{actor="session-1"}`]; got != 7 {
		t.Fatalf("gauge = %v, want 7", got)
	}
}

func TestRegistryHistogram(t *testing.T) {
	r := NewRegistry()
	for _, v := range []float64{0.002, 0.3, 1.5, 40} {
		r.Observe("duration_seconds", v, "kind", "tool")
	}
	snap := r.Snapshot()
	if got := snap[`duration_seconds_count{kind="tool"}`]; got != 4 {
		t.Fatalf("count = %v, want 4", got)
	}
	if got := snap[`duration_seconds_bucket{kind="tool",le="0.01"}`]; got != 1 {
		t.Fatalf("small bucket = %v, want 1", got)
	}
	if got := snap[`duration_seconds_bucket{kind="tool",le="+Inf"}`]; got != 4 {
		t.Fatalf("inf bucket = %v, want 4", got)
	}
	text := r.RenderText()
	if !strings.Contains(text, `duration_seconds_sum{kind="tool"}`) {
		t.Fatalf("render missing sum:\n%s", text)
	}
}

func TestRegistryConcurrency(t *testing.T) {
	r := NewRegistry()
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				r.IncCounter("ops_total")
				r.SetGauge("g", float64(j))
				r.Observe("h", 0.5)
			}
		}()
	}
	wg.Wait()
	if got := r.Snapshot()["ops_total"]; got != 1600 {
		t.Fatalf("ops_total = %v, want 1600", got)
	}
}

func TestRegistryOddLabelsIgnored(t *testing.T) {
	r := NewRegistry()
	r.IncCounter("x", "only-key") // odd label count: call ignored, no series recorded
	r.Observe("h", 1, "k")
	if got := r.Snapshot(); len(got) != 0 {
		t.Fatalf("expected empty snapshot, got %v", got)
	}
}
