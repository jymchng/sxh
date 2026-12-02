// Package observability provides structured logging setup and a small,
// dependency-free metrics registry used across the sxh daemon.
//
// # Logging
//
// [NewLogger] builds the process-wide [log/slog] logger from the
// configured level and format ("json", the default, or "text"); output
// goes to standard error. [ParseLevel] maps "debug", "info" (or empty),
// "warn"/"warning" and "error" to a [slog.Level] and returns an error for
// anything else (together with the info level, so callers can log the
// misconfiguration and carry on). [NewNopLogger] returns a logger that
// discards everything, for tests and optional instrumentation paths.
// Callers must not pass secrets to the logger.
//
// # Metrics
//
// A [Registry] supports counters ([Registry.IncCounter],
// [Registry.AddCounter]), gauges ([Registry.SetGauge]) and
// histogram-style observations ([Registry.Observe], with fixed buckets
// from 1ms to 120s). Series are identified by a name plus flat
// key/value label pairs passed as alternating strings:
//
//	m := observability.NewRegistry()
//	m.IncCounter("sxh_actor_messages_total", "actor", "system")
//	m.Observe("sxh_actor_message_latency_seconds", 0.012, "actor", "system")
//	text := m.RenderText()
//
// A call with an odd number of label strings is silently ignored and
// records nothing. [Registry.Snapshot] returns a flat copy of all series
// (histograms are expanded into _count, _sum and cumulative _bucket
// entries, including a +Inf bucket); [Registry.RenderText] renders the
// snapshot as sorted "series value" lines. Label values are rendered
// unquoted, as name{key=value}, so the output is Prometheus-like but not
// strictly Prometheus text format; an exporter can be layered on top of
// Snapshot without touching instrumented code.
//
// A Registry is safe for concurrent use. The actor runtime, the outbox
// dispatcher and the daemon wiring in
// [github.com/sxh-io/sxh/internal/application] record into one shared
// Registry.
package observability
