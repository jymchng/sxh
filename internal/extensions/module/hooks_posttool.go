package extmodule

import (
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/codemode"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
)

// maxHookResponse bounds the output copied into tool_response.
const maxHookResponse = 64 << 10

// toolResponse is a call's tool_response as Claude Code 2.1.337 gives it
// to PostToolUse hooks: the tool's result object (Bash's {stdout, stderr,
// interrupted, …}, Read's {type, file}, …), the text for other tools.
func toolResponse(call *agent.ToolCallInfo, result *tools.Result) any {
	out := clipText(result.Output, maxHookResponse)
	var in map[string]any
	_ = json.Unmarshal(call.Input, &in)
	str := func(k string) string { s, _ := in[k].(string); return s }
	path := str("file_path")
	if path == "" {
		path = str("path")
	}
	lines := func(s string) int {
		if s == "" {
			return 0
		}
		return strings.Count(strings.TrimRight(s, "\n"), "\n") + 1
	}
	interrupted, _ := result.Data["interrupted"].(bool)
	switch call.Name {
	case codemode.ToolName:
		// Code Mode: the script's output record (CODEMODE-10).
		if r, ok := result.Data[codemode.DataOutput]; ok && r != nil {
			return r
		}
	case "Bash":
		r := map[string]any{"stdout": out, "stderr": "", "interrupted": interrupted, "isImage": false, "noOutputExpected": false}
		if d, ok := result.Data["bashEditDiff"]; ok && d != nil {
			r["bashEditDiff"] = d
		}
		if bg, _ := result.Data["backgrounded"].(bool); bg {
			// A command moved to the background (Claude Code 2.1.353,
			// live: captures cc-2.1.353/tool-call-markers p15, D352-58):
			// the task's id and output file; one moved so that a message
			// can be read is an empty success, with none of the output
			// printed so far, and carries both marks.
			if id, _ := result.Data["process_id"].(string); id != "" {
				r["backgroundTaskId"] = id
			}
			if f, _ := result.Data["output_file"].(string); f != "" {
				r["backgroundOutputPath"] = f
			}
			forMessage, _ := result.Data["backgroundedToDeliverMessage"].(bool)
			forReport, _ := result.Data["backgroundedForAgentReport"].(bool)
			if forMessage || forReport {
				r["stdout"] = ""
				r["backgroundedForAgentReport"] = true
			}
			if forMessage {
				r["backgroundedToDeliverMessage"] = true
			}
		}
		return r
	case "Read":
		start := 1
		if v, ok := in["offset"].(float64); ok && v > 0 {
			start = int(v)
		}
		n := lines(out)
		return map[string]any{"type": "text", "file": map[string]any{
			"filePath": path, "content": out, "numLines": n, "startLine": start, "totalLines": start - 1 + n,
		}}
	case "Write":
		typ := "create"
		if strings.Contains(strings.ToLower(out), "updated") {
			typ = "update"
		}
		return map[string]any{"type": typ, "filePath": path, "content": str("content"), "structuredPatch": []any{}, "originalFile": nil}
	case "Edit":
		replaceAll, _ := in["replace_all"].(bool)
		return map[string]any{"filePath": path, "oldString": str("old_string"), "newString": str("new_string"),
			"originalFile": nil, "structuredPatch": []any{}, "userModified": false, "replaceAll": replaceAll}
	case "Glob":
		files := nonEmptyLines(out)
		return map[string]any{"durationMs": durationOf(result), "numFiles": len(files), "filenames": files, "truncated": false}
	case "Grep":
		mode := str("output_mode")
		if mode == "" {
			mode = "files_with_matches"
		}
		r := map[string]any{"mode": mode}
		if mode == "files_with_matches" {
			files := nonEmptyLines(out)
			r["numFiles"], r["filenames"] = len(files), files
		} else {
			r["numFiles"], r["filenames"], r["content"], r["numLines"] = 0, []string{}, out, lines(out)
		}
		return r
	case "AskUserQuestion":
		// Claude Code's {questions, answers, annotations?}: each answer
		// is the chosen label (several joined by ", ") or the text.
		raw, _ := json.Marshal(result.Data["answers"])
		var given struct {
			Answers     map[string]any `json:"answers"`
			Annotations map[string]any `json:"annotations"`
		}
		if json.Unmarshal(raw, &given) != nil || given.Answers == nil {
			break
		}
		answers := map[string]string{}
		for q, v := range given.Answers {
			switch a := v.(type) {
			case string:
				answers[q] = a
			case []any:
				parts := make([]string, 0, len(a))
				for _, x := range a {
					if s, ok := x.(string); ok {
						parts = append(parts, s)
					}
				}
				answers[q] = strings.Join(parts, ", ")
			case map[string]any: // {"other": "<text>"}
				answers[q], _ = a["other"].(string)
			}
		}
		if given.Annotations == nil {
			given.Annotations = map[string]any{}
		}
		r := map[string]any{"questions": in["questions"], "answers": answers, "annotations": given.Annotations}
		if afk := durationKey(result, "afk_timeout_ms"); afk > 0 {
			// The dialog went on by itself (Claude Code's afkTimeoutMs).
			r["afkTimeoutMs"] = afk
		}
		return r
	case "Skill":
		// Claude Code 2.1.337's Skill output: {success, commandName} for
		// a skill loaded into the conversation, with status "forked",
		// agentId and result for one that ran in a subagent.
		name, _ := result.Data["name"].(string)
		if name == "" {
			name = strings.TrimPrefix(strings.TrimSpace(str("skill")), "/")
		}
		r := map[string]any{"success": true, "commandName": name}
		if result.Data["context"] == "fork" {
			r["status"] = "forked"
			if id, _ := result.Data["child_session_id"].(string); id != "" {
				r["agentId"] = id
			}
			if bg, _ := result.Data["background"].(bool); bg {
				r["background"] = true
			}
			r["result"] = out
		}
		return r
	case "ScheduleWakeup":
		// Claude Code's {scheduledFor, clampedDelaySeconds, wasClamped},
		// with stopped and cancelledWakeups when the call ended the loop.
		if _, ok := result.Data["scheduledFor"]; !ok {
			break
		}
		r := map[string]any{"scheduledFor": result.Data["scheduledFor"],
			"clampedDelaySeconds": result.Data["clampedDelaySeconds"], "wasClamped": result.Data["wasClamped"]}
		if stopped, _ := result.Data["stopped"].(bool); stopped {
			r["stopped"], r["cancelledWakeups"] = true, result.Data["cancelledWakeups"]
		} else {
			r["endsTurnWhenAlone"] = false
		}
		// 2.1.354: whether the wakeup belongs to no loop.
		if v, ok := result.Data["outsideLoop"]; ok {
			r["outsideLoop"] = v
		}
		return r
	case "WebFetch":
		return map[string]any{"bytes": len(out), "code": 200, "codeText": "OK", "result": out, "durationMs": durationOf(result), "url": str("url")}
	}
	if strings.HasPrefix(call.Name, "mcp__") {
		return []map[string]any{{"type": "text", "text": out}}
	}
	return out
}

func nonEmptyLines(s string) []string {
	out := []string{}
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}

func durationOf(r *tools.Result) int64 { return durationKey(r, "duration_ms") }

// durationKey reads a number of milliseconds from a result's data.
func durationKey(r *tools.Result, key string) int64 {
	switch v := r.Data[key].(type) {
	case int64:
		return v
	case int:
		return int64(v)
	case float64:
		return int64(v)
	}
	return 0
}

// updatedOutputText reads a PostToolUse hook's updatedToolOutput as the
// text the model gets: a string as it is, a tool's result object by the
// tool's shape (Bash's stdout and stderr, Read's file.content, Grep's
// content or filenames, Glob's filenames, WebFetch's result), an MCP
// content array by its text blocks. ok is false when it does not fit.
func updatedOutputText(tool string, raw json.RawMessage) (string, bool) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, true
	}
	if strings.HasPrefix(tool, "mcp__") {
		var blocks []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(raw, &blocks) == nil {
			var parts []string
			for _, b := range blocks {
				if b.Type == "text" {
					parts = append(parts, b.Text)
				}
			}
			return strings.Join(parts, "\n"), true
		}
		var obj struct {
			Content json.RawMessage `json:"content"`
		}
		if json.Unmarshal(raw, &obj) == nil && len(obj.Content) > 0 {
			return updatedOutputText(tool, obj.Content)
		}
		return "", false
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return "", false
	}
	get := func(k string) (string, bool) {
		var v string
		if r, ok := m[k]; ok && json.Unmarshal(r, &v) == nil {
			return v, true
		}
		return "", false
	}
	list := func(k string) (string, bool) {
		var v []string
		if r, ok := m[k]; ok && json.Unmarshal(r, &v) == nil {
			return strings.Join(v, "\n"), true
		}
		return "", false
	}
	switch tool {
	case codemode.ToolName:
		// The same shape as the output record: only its known string
		// fields, with result, error or stdout among them.
		var o codemode.Output
		known := map[string]bool{"result": true, "stdout": true, "stderr": true, "error": true, "code": true}
		for k := range m {
			if !known[k] {
				return "", false
			}
		}
		res, okR := get("result")
		errText, okE := get("error")
		stdout, okS := get("stdout")
		if !okR && !okE && !okS {
			return "", false
		}
		o.Result, o.Error, o.Stdout = res, errText, stdout
		o.Stderr, _ = get("stderr")
		text, _ := o.Text()
		return text, true
	case "Bash":
		out, ok := get("stdout")
		if !ok {
			return "", false
		}
		if e, _ := get("stderr"); e != "" {
			out = strings.TrimRight(out, "\n") + "\n" + e
		}
		return out, true
	case "Read":
		var f struct {
			File *struct {
				Content *string `json:"content"`
			} `json:"file"`
		}
		if json.Unmarshal(raw, &f) == nil && f.File != nil && f.File.Content != nil {
			return *f.File.Content, true
		}
	case "Grep":
		if c, ok := get("content"); ok {
			return c, true
		}
		return list("filenames")
	case "Glob":
		return list("filenames")
	case "WebFetch":
		return get("result")
	}
	return "", false
}

// postToolUseFeedback is what the model gets from PostToolUse hooks
// after the result, as Claude Code 2.1.354 words it: each blocking error
// ("<hook> hook blocking error from command: \"<command>\": [<command>]:
// <stderr>") and the additional context ("<hook> hook additional
// context: …"), each in a system reminder. A model that takes system
// messages gets them as one (providers.PlaceSystemMessages).
func postToolUseFeedback(name string, res hooks.Result) []string {
	var out []string
	for _, o := range res.Outcomes {
		if o.Blocked {
			out = append(out, systemReminder(blockingErrorText(name, o)))
		}
	}
	if len(res.Context) > 0 {
		out = append(out, systemReminder(additionalContextText(name, res.Context)))
	}
	return out
}

func systemReminder(text string) string {
	return "<system-reminder>\n" + text + "\n</system-reminder>"
}
