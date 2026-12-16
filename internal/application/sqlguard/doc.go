// Package sqlguard holds the SQL count guard of the daemon
// (PERF-GUARD-02): a test that runs whole turns on the full daemon
// (every area of internal/modules/all, which the tests of
// internal/application must not link) and counts the database work.
package sqlguard
