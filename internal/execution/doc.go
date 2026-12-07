// Package execution provides the process execution backend: managed child
// processes with process-group termination, timeouts, output caps and
// working-directory/environment configuration. Context cancellation is
// never assumed to terminate a child tree on its own: the runner kills the
// whole process group explicitly, first gracefully, then forcibly.
//
// In the sxh architecture this is the lowest layer of the execution plane:
// the shell tool of [github.com/sxh-io/sxh/internal/tools/builtin]
// (execute_shell) is its caller, running inside an embedded worker (see
// internal/workers). Which shell runs a command, its snapshot and its
// working directory are decided above this package, in internal/shellenv:
// callers hand [Run] a ready argument vector. The package knows nothing about sessions, permissions
// or events; the tool executor gates and audits the call before it gets
// here.
//
// # API
//
// [Run] executes a program with arguments under [Options] and returns a
// [Result]; [RunShell] is shorthand for running a script with
// "/bin/sh -c". Options are optional: Dir sets the working directory,
// Env the environment, Timeout bounds the run (default 60s),
// MaxOutputBytes caps each of stdout and stderr (default 1 MiB), Grace
// is the kill grace period (default 1.5s, Claude Code's), and MergeOutput
// gives stdout and stderr one pipe.
//
// # Semantics
//
//   - The child is started in its own process group (Setpgid), so
//     descendants can be terminated as a tree. When the timeout or the
//     caller's context fires, the runner sends SIGTERM to the whole group
//     itself and SIGKILL to what is left of it after Grace, as Claude
//     Code 2.1.337 stops a Bash command.
//   - A non-zero exit status is a result, not an error: Result.ExitCode
//     carries it, and the error return is nil. A process killed by a signal
//     reports exit code -1. A failure to start, or another wait error, is
//     returned as an error.
//   - On timeout, Result.TimedOut and Result.Killed are set and the error is
//     nil, so callers can distinguish a timeout from a failure.
//   - If the caller's context is cancelled, Run returns the partial Result
//     together with the context's error.
//   - Output beyond MaxOutputBytes per stream is silently dropped (there is
//     no truncation flag); the child is not blocked or killed for producing
//     it.
//   - If Options.Env is non-nil it becomes the child's whole environment
//     (nil inherits the daemon's environment). Despite the Options field
//     comment, entries are not appended to the parent environment, so an
//     empty non-nil slice yields an empty environment.
//
// # Concurrency
//
// Run keeps no package-level state, so it is safe for concurrent use; each
// call owns its child, buffers and a short-lived watcher goroutine that is
// released when the process is reaped. The implementation relies on
// POSIX process groups and signals, so it targets Unix systems.
//
// # Example
//
//	res, err := execution.RunShell(ctx, "go test ./...", execution.Options{
//		Dir:     workspaceRoot,
//		Timeout: 30 * time.Second,
//	})
//	if err != nil {
//		return err // start failure or caller cancellation
//	}
//	if res.TimedOut {
//		// the whole process tree was killed
//	}
//	fmt.Printf("exit=%d\n%s", res.ExitCode, res.Stdout)
package execution
