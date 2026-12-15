package main

import (
	"context"
	"fmt"
	"io"

	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// Code Mode (docs/protocol/code-mode.md): at start the client sends its
// own value of SXH_EXPERIMENTAL_CODE_MODE (or CLAUDE_CODE_EXPERIMENTAL_CODE_MODE)
// and the daemon decides for the session; an interactive start whose
// opt-in was never answered shows the dialog and sends the answer.

// codeModeState is session.code_mode's result.
type codeModeState struct {
	State   string `json:"state"`
	Reason  string `json:"reason"`
	Line    string `json:"line"`
	Warning bool   `json:"warning"`
	Status  string `json:"status"`
	Notice  string `json:"notice"`
}

// codeModeEnv is the client's value of the variable (nil when unset).
func codeModeEnv() *string {
	if v, ok := envx.Lookup("SXH_EXPERIMENTAL_CODE_MODE"); ok {
		return &v
	}
	return nil
}

// codeModeStart decides Code Mode for a session. ask shows the opt-in
// dialog (nil: no person to ask); it returns "accept", "decline" or ""
// (the person left without an answer).
func codeModeStart(ctx context.Context, link daemonlink.Link, caps daemonlink.Capabilities, sid string, interactive, background bool,
	ask func() string, stderr io.Writer) (codeModeState, bool) {
	var st codeModeState
	if !caps.Features["code_mode"] {
		return st, true
	}
	env := codeModeEnv()
	params := map[string]any{"session_id": sid, "env": env, "interactive": interactive && ask != nil, "background": background}
	if err := link.Call(ctx, "session.code_mode", params, &st); err != nil {
		if env != nil {
			fmt.Fprintln(stderr, "sxh: Code Mode:", err)
		}
		return codeModeState{}, true
	}
	if st.State != "opt_in" || ask == nil {
		return st, true
	}
	answer := ask()
	if answer == "" {
		return st, false
	}
	params["answer"] = answer
	if err := link.Call(ctx, "session.code_mode", params, &st); err != nil {
		fmt.Fprintln(stderr, "sxh: Code Mode:", err)
		return codeModeState{}, true
	}
	return st, true
}
