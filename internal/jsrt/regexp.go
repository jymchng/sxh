package jsrt

import (
	"time"

	"github.com/dlclark/regexp2/v2"
)

// RegexpLimit is how long one match of a backtracking regular expression
// may take. The engine cannot be interrupted inside a match, so without
// a limit such an expression runs past every watchdog and holds its
// goroutine for good. A match that takes longer throws a RangeError; an
// interrupt that came meanwhile then stops the script, also one that
// catches the error.
const RegexpLimit = 5 * time.Second

// goja compiles the expressions Go's regexp cannot run (lookaheads,
// backreferences) with regexp2, which has no setting per runtime; the
// matchers of mods (internal/mods/host) use it too.
func init() { regexp2.DefaultMatchTimeout = RegexpLimit }
