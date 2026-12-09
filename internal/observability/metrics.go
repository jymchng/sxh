package observability

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// defaultBuckets covers sub-second tool calls up to multi-minute turns.
var defaultBuckets = []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 120}

// Registry is a small thread-safe metrics registry supporting counters,
// gauges and histogram-style observations with flat label sets. It is
// intentionally dependency free; a Prometheus exporter can be layered on
// top of Snapshot without touching instrumented code.
type Registry struct {
	mu       sync.RWMutex
	counters map[string]float64
	gauges   map[string]float64
	hists    map[string]*histogram
	buckets  []float64
}

type histogram struct {
	count uint64
	sum   float64
	bins  map[float64]uint64 // cumulative bucket counts
}

// NewRegistry returns a registry using default latency buckets.
func NewRegistry() *Registry {
	return &Registry{
		counters: map[string]float64{},
		gauges:   map[string]float64{},
		hists:    map[string]*histogram{},
		buckets:  defaultBuckets,
	}
}

// key renders name and label pairs into a stable series key.
func key(name string, labels []string) (string, error) {
	if len(labels)%2 != 0 {
		return "", fmt.Errorf("metrics: odd number of label parts for %s", name)
	}
	if len(labels) == 0 {
		return name, nil
	}
	pairs := make([]string, 0, len(labels)/2)
	for i := 0; i < len(labels); i += 2 {
		pairs = append(pairs, labels[i]+"="+quoteLabel(labels[i+1]))
	}
	sort.Strings(pairs)
	return fmt.Sprintf("%s{%s}", name, strings.Join(pairs, ",")), nil
}

// IncCounter increments a monotonically increasing counter by 1.
func (r *Registry) IncCounter(name string, labels ...string) { r.AddCounter(name, 1, labels...) }

// AddCounter increments a counter by delta (delta may be fractional).
func (r *Registry) AddCounter(name string, delta float64, labels ...string) {
	k, err := key(name, labels)
	if err != nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.counters[k] += delta
}

// SetGauge sets the current value of a gauge series.
func (r *Registry) SetGauge(name string, v float64, labels ...string) {
	k, err := key(name, labels)
	if err != nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.gauges[k] = v
}

// Observe records one value into a histogram series.
func (r *Registry) Observe(name string, v float64, labels ...string) {
	k, err := key(name, labels)
	if err != nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	h, ok := r.hists[k]
	if !ok {
		h = &histogram{bins: map[float64]uint64{}}
		for _, b := range r.buckets {
			h.bins[b] = 0
		}
		r.hists[k] = h
	}
	h.count++
	h.sum += v
	for _, b := range r.buckets {
		if v <= b {
			h.bins[b]++
		}
	}
}

// Snapshot returns a flat copy of all series. Counters and gauges map to
// their value; histogram series expose _count, _sum and _bucket entries
// rendered as name{le="bound"} plus a +Inf bucket.
func (r *Registry) Snapshot() map[string]float64 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[string]float64, len(r.counters)+len(r.gauges)+len(r.hists)*4)
	for k, v := range r.counters {
		out[k] = v
	}
	for k, v := range r.gauges {
		out[k] = v
	}
	for k, h := range r.hists {
		name, labels := k, ""
		if i := strings.IndexByte(k, '{'); i >= 0 {
			name, labels = k[:i], strings.TrimSuffix(k[i+1:], "}")
		}
		withLabels := func(suffix string) string {
			if labels == "" {
				return name + suffix
			}
			return name + suffix + "{" + labels + "}"
		}
		bucket := func(le string) string {
			if labels == "" {
				return name + `_bucket{le="` + le + `"}`
			}
			return name + "_bucket{" + labels + `,le="` + le + `"}`
		}
		out[withLabels("_count")] = float64(h.count)
		out[withLabels("_sum")] = h.sum
		for b, c := range h.bins {
			out[bucket(trimFloat(b))] = float64(c)
		}
		out[bucket("+Inf")] = float64(h.count)
	}
	return out
}

// RenderText produces a Prometheus text-format representation.
func (r *Registry) RenderText() string {
	snap := r.Snapshot()
	keys := make([]string, 0, len(snap))
	for k := range snap {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		b.WriteString(" ")
		b.WriteString(strconv.FormatFloat(snap[k], 'g', -1, 64))
		b.WriteString("\n")
	}
	return b.String()
}

// quoteLabel renders a label value as the Prometheus text format wants it:
// in double quotes, with backslash, double quote and newline escaped.
func quoteLabel(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `"`, `\"`)
	v = strings.ReplaceAll(v, "\n", `\n`)
	return `"` + v + `"`
}

func trimFloat(f float64) string {
	return strconv.FormatFloat(f, 'g', -1, 64)
}
