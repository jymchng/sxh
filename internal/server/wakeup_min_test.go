package server

import "github.com/sxh-io/sxh/internal/tools/builtin"

// The wakeup tests of this package wait for a wakeup of a second or two:
// below Claude Code's 60-second clamp.
func init() { builtin.SetMinWakeupSecondsForTests(1) }
