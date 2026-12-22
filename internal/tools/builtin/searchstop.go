package builtin

import (
	"context"
	"fmt"
	"time"

	"github.com/sxh-io/sxh/internal/tools"
)

// A Grep or Glob that ended early says so, with what it had found (Claude
// Code 2.1.354, live, D354-85; capture cc-2.1.354/search-cut-short).
const (
	searchTimedOut  = "The search stopped before it finished, most likely at its time limit, so these results are incomplete: more matches may exist. Search a more specific path or pattern."
	searchMessage   = "The search stopped before it finished, because a new message interrupted it. These results are incomplete: more matches may exist."
	searchMessage0  = tools.InterruptedForToolUse + "\nThe search stopped before it finished, because a new message interrupted it. It is incomplete: no results are shown, but matches may exist."
	searchTimedOut0 = "Ripgrep search timed out after %d %s. The search may have matched files but did not complete in time. Try searching a more specific path or pattern."
)

// cutShort is the result of a search that ended early with out and data
// (found: it had matches). parent is the call's context, limit the
// search's own time limit.
func cutShort(parent context.Context, limit time.Duration, found bool, out string, data map[string]any) tools.Result {
	message := tools.StoppedForMessage(parent)
	if !found && !message && parent.Err() == nil {
		secs := int(limit / time.Second)
		unit := "seconds"
		if secs == 1 {
			unit = "second"
		}
		return tools.Result{Output: fmt.Sprintf(searchTimedOut0, secs, unit), IsError: true}
	}
	if data == nil {
		data = map[string]any{}
	}
	data["timed_out"] = true
	note := searchTimedOut
	if message {
		data[tools.DataStoppedByMessage] = true
		if note = searchMessage; !found {
			return tools.Result{Output: searchMessage0, IsError: true, Data: data}
		}
	}
	return tools.Result{Output: note + "\n\n" + out, Data: data}
}
