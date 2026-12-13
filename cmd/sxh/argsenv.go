package main

import (
	"encoding/json"
	"errors"

	"github.com/sxh-io/sxh/internal/envx"
)

// argsFromEnvFlag is Claude Code 2.1.346's --args-from-env: a program
// that starts sxh passes the arguments in CLAUDE_CODE_ARGS_FROM_ENV
// (SXH_ARGS_FROM_ENV), a JSON list of strings, instead of on the
// command line (fact 16:108; live, captures/cc-2.1.346/misc-env). The
// flag counts only as the first argument: the list takes its place and
// the arguments after it follow. Elsewhere it is an unknown option, and
// the variable alone does nothing.
const argsFromEnvFlag = "--args-from-env"

var errArgsFromEnv = errors.New("Error: --args-from-env was given, but CLAUDE_CODE_ARGS_FROM_ENV does not hold a JSON list of strings. Nothing was started. The program that starts sxh must set both.")

// argsFromEnv expands a leading --args-from-env.
func argsFromEnv(args []string) ([]string, error) {
	if len(args) == 0 || args[0] != argsFromEnvFlag {
		return args, nil
	}
	var list []string
	if err := json.Unmarshal([]byte(envx.Get("CLAUDE_CODE_ARGS_FROM_ENV")), &list); err != nil || list == nil {
		return nil, errArgsFromEnv
	}
	return append(list, args[1:]...), nil
}
