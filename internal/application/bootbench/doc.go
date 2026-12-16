// Package bootbench holds the daemon boot benchmarks (OWN-070,
// docs/perf/research/startup.md). They live in their own package because
// they register every daemon module (internal/modules/all), which must
// not leak into the application package's own tests.
package bootbench
