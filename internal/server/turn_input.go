package server

import (
	"encoding/json"
	"errors"
	"strings"
)

// FeatureInputBlocks advertises turn.submit with an array input: the
// turn's user message carries one text block per element
// (docs/protocol/turns.md "Input blocks").
const FeatureInputBlocks = "input_blocks"

func init() { RegisterFeatures(FeatureInputBlocks) }

// turnInput is turn.submit's input: a string, or an array of text
// blocks (strings or {type: "text", text}).
type turnInput struct {
	text   string
	blocks []string
	// images are the image blocks (feature image_input, input_images.go).
	images []inputImage
}

func (t *turnInput) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "" || s == "null" {
		return nil
	}
	if s[0] == '"' {
		return json.Unmarshal(b, &t.text)
	}
	var raw []json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return errors.New("input must be a string or an array of text blocks")
	}
	for _, r := range raw {
		var str string
		if json.Unmarshal(r, &str) == nil {
			t.blocks = append(t.blocks, str)
			continue
		}
		var blk struct {
			Type string `json:"type"`
			Text string `json:"text"`
			inputImage
		}
		if err := json.Unmarshal(r, &blk); err == nil && blk.Type == "image" {
			if blk.Data == "" && blk.ImageID == "" {
				return errors.New("an image block needs data or image_id")
			}
			t.images = append(t.images, blk.inputImage)
			continue
		}
		if err := json.Unmarshal(r, &blk); err != nil || (blk.Type != "" && blk.Type != "text") {
			return errors.New("input blocks must be strings, {type: \"text\", text} or {type: \"image\", media_type, data}")
		}
		t.blocks = append(t.blocks, blk.Text)
	}
	if len(t.blocks) == 1 {
		t.text, t.blocks = t.blocks[0], nil
	}
	return nil
}
