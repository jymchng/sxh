package main

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// Responses the model's safeguards stopped, in the stream-json messages
// of Claude Code 2.1.354 (OWN-106, D354-24;
// docs/cc-parity/captures/cc-2.1.354/print/refusal-stream.txt).

// The kinds of the items sxh-daemon leaves (docs/protocol/turns.md).
const (
	kindRefusalRetry    = "refusal_retry"
	kindPromptWithdrawn = "blocked_prompt_withdrawn"
	// structuredEnforce starts the reminder of a --json-schema run that
	// did not call StructuredOutput.
	structuredEnforce = "[structured-output-enforce] "
)

// turnRefusal is the turn.failed field error_refusal.
type turnRefusal struct {
	Model       string `json:"model"`
	Category    string `json:"category"`
	Explanation string `json:"explanation"`
	MessageID   string `json:"message_id"`
	// Structured: the refused response gave the structured output.
	Structured bool `json:"structured"`
}

func refusalOf(t *state.Turn) *turnRefusal {
	if t == nil || t.Metadata["error_refusal"] == "" {
		return nil
	}
	var r turnRefusal
	if json.Unmarshal([]byte(t.Metadata["error_refusal"]), &r) != nil {
		return nil
	}
	return &r
}

// ccNoteItem writes what sxh-daemon told the model in the user's place:
// the notice and the message after a refused response, the notice of a
// withdrawn prompt, the structured output reminder.
func (r headlessRun) ccNoteItem(it *state.Item, parent any, base func(string, map[string]any) map[string]any) {
	var c struct {
		Text    string      `json:"text"`
		Kind    string      `json:"kind"`
		Source  string      `json:"source"`
		Refused string      `json:"refused_message_id"`
		Hook    *promptHook `json:"prompt_hook"`
	}
	if json.Unmarshal(it.Content, &c) != nil {
		return
	}
	notice := func(level, tag string) {
		if parent != nil {
			return
		}
		m := map[string]any{"type": "system", "subtype": "informational", "content": c.Text, "level": level,
			"uuid": ccUUID(it.ID), "session_id": r.sid, "written_at": ccTime(it.CreatedAt)}
		if tag != "" {
			m["tag"] = tag
		}
		r.cc.written[it.ID] = true
		r.emit(m)
	}
	synthetic := func(text string) map[string]any {
		r.cc.written[it.ID] = true
		if parent == nil {
			r.cc.toolResults++ // it counts as a turn
		}
		m := base("user", map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": text}}})
		m["isSynthetic"] = true
		return m
	}
	switch {
	case strings.HasPrefix(c.Text, structuredEnforce) && c.Source == "reminder":
		r.emit(synthetic(c.Text))
	case c.Kind == kindPromptHook && c.Hook != nil:
		if parent == nil {
			m := c.Hook.message(c.Text)
			m["uuid"], m["session_id"], m["written_at"] = ccUUID(it.ID), r.sid, ccTime(it.CreatedAt)
			r.cc.written[it.ID] = true
			r.emit(m)
		}
	case c.Kind == kindRefusalRetry:
		notice("notice", "")
	case c.Kind == kindPromptWithdrawn:
		notice("warning", kindPromptWithdrawn)
	case c.Source == kindRefusalRetry:
		// The text without the <system-reminder> the model gets it in.
		m := synthetic(strings.TrimSuffix(strings.TrimPrefix(c.Text, "<system-reminder>\n"), "\n</system-reminder>"))
		m["refusal_retry"] = true
		if parent == nil {
			m["refused_message_id"] = c.Refused
		}
		r.emit(m)
	}
}

// ccRefusalNoFallback writes the message Claude Code sends before the
// error of a refused response.
func (r headlessRun) ccRefusalNoFallback(s *state.Session, t *state.Turn, ref *turnRefusal) {
	var user any
	for _, it := range s.Items() {
		if it.TurnID == t.ID && it.Type == state.ItemUser {
			user = ccUUID(it.ID)
		}
	}
	m := map[string]any{"type": "system", "subtype": "model_refusal_no_fallback", "original_model": ref.Model,
		"request_id": nullable(t.Metadata["error_request_id"]), "api_refusal_category": nullable(ref.Category),
		"api_refusal_explanation": nullable(ref.Explanation), "refused_user_message_uuid": user, "content": "",
		"uuid": ccUUID(r.sid, t.ID, "refusal-no-fallback"), "session_id": r.sid}
	if t.CompletedAt != nil {
		m["written_at"] = ccTime(*t.CompletedAt)
	}
	r.emit(m)
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

var (
	refusalPolicyLink = regexp.MustCompile(`(flagged this (?:message|session)) \((https://\S+)\)`)
	refusalLearnLink  = regexp.MustCompile(`Learn more: (https://\S+)`)
)

// refusalLinks are the links of a refusal's error text
// (api_error_params.links).
func refusalLinks(text string) []any {
	links := []any{}
	if m := refusalPolicyLink.FindStringSubmatch(text); m != nil {
		links = append(links, map[string]any{"kind": "usage_policy", "text": m[0], "label": m[1], "url": m[2]})
	}
	if m := refusalLearnLink.FindStringSubmatch(text); m != nil {
		links = append(links, map[string]any{"kind": "learn_more", "text": m[0], "label": "Learn more", "url": m[1]})
	}
	return links
}

// ccRefusalMessage puts what Claude Code says of a refusal on its API
// error message.
func ccRefusalMessage(msg map[string]any, ref *turnRefusal, text string) {
	inner, _ := msg["message"].(map[string]any)
	inner["stop_reason"] = "refusal"
	if ref.Category != "" || ref.Explanation != "" {
		inner["stop_details"] = map[string]any{"type": "refusal", "category": nullable(ref.Category), "explanation": nullable(ref.Explanation)}
	}
	msg["error"] = "invalid_request"
	msg["api_error_params"] = map[string]any{"links": refusalLinks(text)}
	msg["refused_message_id"] = ref.MessageID
}

// startsOver reports the message after which the turn's answer is
// written anew: what the response before it said is not the result.
func startsOver(it *state.Item) bool {
	var c struct {
		Source string `json:"source"`
		Text   string `json:"text"`
	}
	return json.Unmarshal(it.Content, &c) == nil && (c.Source == kindRefusalRetry || strings.HasPrefix(c.Text, structuredEnforce))
}
