package server

// process_wrapper: this daemon starts its own processes (its successor
// on restart, the /autofix-pr watcher) under the corporate launcher of
// the processWrapper setting or CLAUDE_CODE_PROCESS_WRAPPER
// (internal/procwrap, owner decision OWN-040).
func init() { RegisterFeatures("process_wrapper") }
