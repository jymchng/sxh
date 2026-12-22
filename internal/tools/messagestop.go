package tools

import (
	"context"
	"errors"
)

// ErrMessageStop matches (errors.Is) the cancellation cause of a turn cut
// to deliver a message of the user at once ("send now").
var ErrMessageStop = errors.New("a new message stopped the call")

// StoppedForMessage reports whether ctx was cancelled for that.
func StoppedForMessage(ctx context.Context) bool {
	return ctx.Err() != nil && errors.Is(context.Cause(ctx), ErrMessageStop)
}

// DataStoppedByMessage marks (Result.Data, true) the result of a call
// that ended early for such a message and says so itself: the agent keeps
// it as the call's result.
const DataStoppedByMessage = "stopped_by_message"
