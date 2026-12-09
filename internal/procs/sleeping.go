package procs

import (
	"regexp"
	"strconv"
	"strings"
)

// Claude Code 2.1.337's test of a command that waits by sleeping (the
// bundle's tMe, Atn, Ptn): at most 10000 characters, and either a
// `sleep N` of at least 20 seconds or a loop whose body sleeps.
const (
	sleepingMaxLen     = 10000
	sleepingMinSeconds = 20
)

var (
	sleepCall  = regexp.MustCompile(`(?i)\bsleep(?:\s+-s(?:econds)?)?\s+(\d+(?:\.\d*)?)([smhd]?)\b`)
	loopDo     = regexp.MustCompile(`[;\n][ \t]*do\s`)
	loopDone   = regexp.MustCompile(`[;\n][ \t]*done\b`)
	sleepWord  = regexp.MustCompile(`\bsleep\s`)
	sleepUntil = regexp.MustCompile(`\b(?:until|while)\s+sleep\s`)
	sleepUnits = map[string]float64{"m": 60, "h": 3600, "d": 86400}
)

// Sleeping reports a shell command that waits by sleeping.
func Sleeping(command string) bool {
	if len(command) > sleepingMaxLen {
		return false
	}
	for _, m := range sleepCall.FindAllStringSubmatch(command, -1) {
		n, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			continue
		}
		unit := sleepUnits[strings.ToLower(m[2])]
		if unit == 0 {
			unit = 1
		}
		if n*unit >= sleepingMinSeconds {
			return true
		}
	}
	if sleepUntil.MatchString(command) {
		return true
	}
	// A `do` body, up to its `done`, that sleeps.
	for _, loc := range loopDo.FindAllStringIndex(command, -1) {
		body := command[loc[1]-1:]
		if end := loopDone.FindStringIndex(body); end != nil {
			body = body[:end[0]+1]
		}
		if sleepWord.MatchString(body) {
			return true
		}
	}
	return false
}
