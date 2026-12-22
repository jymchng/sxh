package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// Images in the user messages of --input-format stream-json go to the
// model with the message's text (Claude Code 2.1.354, D354-64, capture
// cc-2.1.354/damaged-images); sxh sent the text alone.

// promptOf is the prompt of a stream-json user message: its text and
// its images. A message of images only has their markers as its text, as
// a prompt of pasted images has.
func promptOf(m any) (string, []daemonlink.SubmitImage) {
	text := userPrompt(m)
	mm, _ := m.(map[string]any)
	blocks, _ := mm["content"].([]any)
	var images []daemonlink.SubmitImage
	var notes []string
	for _, b := range blocks {
		bm, _ := b.(map[string]any)
		src, _ := bm["source"].(map[string]any)
		if bm["type"] != "image" || src["type"] != "base64" {
			continue
		}
		data, _ := src["data"].(string)
		raw, err := base64.StdEncoding.DecodeString(data)
		switch http.DetectContentType(raw) {
		case "image/png", "image/jpeg", "image/gif", "image/webp":
			if err == nil {
				images = append(images, daemonlink.SubmitImage{Data: raw})
				continue
			}
		}
		// The daemon takes no such image: the rest of the prompt goes.
		notes = append(notes, "[Image could not be processed: Unable to resize image — image processing is unavailable and dimensions could not be read from the file header. Please convert the image to PNG, JPEG, GIF, or WebP.]")
	}
	if text == "" {
		marks := make([]string, len(images))
		for i := range images {
			marks[i] = fmt.Sprintf("[Image #%d]", i+1)
		}
		text = strings.Join(marks, " ")
	}
	if len(notes) > 0 {
		text = strings.TrimSpace(text + "\n" + strings.Join(notes, "\n"))
	}
	return text, images
}

// ccMediaNotice writes the notice of images the API refused as Claude
// Code's stream-json does: a synthetic assistant message. false for any
// other item.
func (r headlessRun) ccMediaNotice(it *state.Item, parent any) bool {
	var c struct {
		Text   string         `json:"text"`
		API    string         `json:"api_error"`
		Error  string         `json:"error"`
		Params map[string]any `json:"api_error_params"`
		Model  string         `json:"images_refused_by"`
	}
	if it.Type != state.ItemSystem || json.Unmarshal(it.Content, &c) != nil || c.API != "media_removed" || c.Text == "" {
		return false
	}
	m := r.syntheticMessage(it.ID, c.Text, "tool_use", nil)
	m["parent_tool_use_id"] = parent
	m["error"], m["api_error"], m["api_error_params"] = c.Error, c.API, c.Params
	if c.Model != "" {
		m["images_left_out_for"] = c.Model
	}
	r.emit(m)
	return true
}

// syntheticMessage is an assistant message no model wrote.
func (r headlessRun) syntheticMessage(id, text, stopReason string, stopSequence any) map[string]any {
	return map[string]any{"type": "assistant", "message": map[string]any{"id": ccUUID(r.sid, id, "api-error"), "type": "message",
		"role": "assistant", "model": "<synthetic>", "content": []any{map[string]any{"type": "text", "text": text}},
		"stop_reason": stopReason, "stop_sequence": stopSequence, "diagnostics": nil, "container": nil, "stop_details": nil,
		"usage": map[string]any{"input_tokens": 0, "output_tokens": 0, "cache_creation_input_tokens": 0, "cache_read_input_tokens": 0,
			"output_tokens_details": nil, "server_tool_use": map[string]any{"web_search_requests": 0, "web_fetch_requests": 0},
			"service_tier": nil, "cache_creation": map[string]any{"ephemeral_1h_input_tokens": 0, "ephemeral_5m_input_tokens": 0},
			"inference_geo": nil, "iterations": nil, "speed": nil, "fallback_credit": nil}, "context_management": nil},
		"parent_tool_use_id": nil, "session_id": r.sid, "uuid": ccUUID(r.sid, id, "api-error-msg"), "timestamp": ccTime(time.Now()),
		"is_api_error_message": true}
}

// imagesLeftOutFor names the model that answered without the
// conversation's images ("" for none).
func imagesLeftOutFor(it *state.Item) string {
	var c struct {
		Model string `json:"images_left_out_for"`
	}
	_ = json.Unmarshal(it.Content, &c)
	return c.Model
}
