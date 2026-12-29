package application

import (
	"math"
	"strconv"
)

// A run's turn limit (print mode's --max-turns, feature turn_max_turns):
// turn.submit {max_turns} is kept as the turn's metadata, the agent loop
// ends the turn in place of the model request after the last allowed one
// (agent.TurnRequest.RunLimit), and the turn is recorded as cancelled
// with the error ReasonMaxTurns. Claude Code 2.1.358 makes no request
// after the last allowed one and records no interruption (parity runs
// oddcli/max-turns-1, max-turns-float and max-turns-continue).
const (
	// MetaMaxTurns is the turn metadata key of turn.submit {max_turns}:
	// the number as it was given.
	MetaMaxTurns = "max_turns"
	// ReasonMaxTurns is the error of a turn ended at its limit.
	ReasonMaxTurns = "max_turns"
	// FeatureTurnMaxTurns advertises turn.submit {max_turns}.
	FeatureTurnMaxTurns = "turn_max_turns"
)

// ValidMaxTurns reports a usable turn.submit max_turns: any finite
// number (0 = no limit; a negative one stops after the first response,
// as Claude Code does).
func ValidMaxTurns(n float64) bool { return !math.IsNaN(n) && !math.IsInf(n, 0) }

// FormatMaxTurns is the metadata value of a limit.
func FormatMaxTurns(n float64) string { return strconv.FormatFloat(n, 'f', -1, 64) }

// runLimitOf is the limit of a turn's metadata (0 = none).
func runLimitOf(meta map[string]string) float64 {
	n, err := strconv.ParseFloat(meta[MetaMaxTurns], 64)
	if err != nil || !ValidMaxTurns(n) {
		return 0
	}
	return n
}
