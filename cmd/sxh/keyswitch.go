package main

import (
	"context"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/pkg/client"
)

// keySwitchText is Claude Code 2.1.341's print-mode refusal to continue
// a session on another sign-in ("Nothing was sent: this session can't
// continue on your current sign-in. To continue it here, sign in again
// with the account or API key it began with. To keep your current
// sign-in, start a new session." and ". To continue on the current
// sign-in, add --allow-account-switch (same session)"), with API keys
// for sign-ins: sxh has no accounts (owner decision 2026-12-10).
const keySwitchText = "Nothing was sent: this session can't continue on your current API key. To continue it here, use the API key it began with. To keep your current API key, start a new session. To continue on the current API key, add --allow-account-switch (same session)"

// keySwitchRefusal checks a resumed print-mode session: when the API key
// its provider sends now is not the one it began with, it returns the
// refusal, unless allow (--allow-account-switch) or
// CLAUDE_CODE_DISABLE_ACCOUNT_DIALOG=1 lets it go on; the session then
// records the current key at its next turn. "" lets the run go on.
func keySwitchRefusal(ctx context.Context, link daemonlink.Link, caps daemonlink.Capabilities, sid string, allow bool, lookup func(string) (string, bool)) string {
	if !caps.Features["api_key_fingerprint"] {
		return ""
	}
	var ml client.ModelList
	if link.Call(ctx, "model.list", map[string]any{"session_id": sid}, &ml) != nil || ml.Session == nil {
		return ""
	}
	start, now := ml.Session.KeyFingerprintAtStart, ml.Session.KeyFingerprint
	if start == "" || now == "" || start == now {
		return ""
	}
	if v, _ := lookup("CLAUDE_CODE_DISABLE_ACCOUNT_DIALOG"); !allow && v != "1" {
		if v, _ := lookup("SXH_DISABLE_ACCOUNT_DIALOG"); v != "1" {
			return keySwitchText
		}
	}
	_, _ = link.Configure(ctx, sid, map[string]any{"api_key_fp": ""})
	return ""
}
