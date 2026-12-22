package agent

import (
	"fmt"
	"strings"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/tools"
)

// Mid-turn delivery of queued prompts (COMP-31; Claude Code 2.1.335,
// docs/cc-parity/research/composer-keys.md §9). A prompt the user queued
// while a turn runs is taken at the next tool-round boundary and stored as
// a user_message item of the running turn with "delivered": "mid_turn".
// The model sees it wrapped the way Claude Code wraps a queued_command
// attachment: a system reminder that says the user sent it while the
// model was working. Transcripts show the bare text.

// DeliveredMidTurn is the user_message "delivered" value of a queued
// prompt taken by a running turn.
const DeliveredMidTurn = "mid_turn"

// The wrapper of a prompt delivered mid-turn. Claude Code's text, with
// the product name changed: `Vxt` ("The user sent a new message while you
// were working:\n") + text + a blank line + `Ynt`, inside
// `<system-reminder>` (`Hf`/`Ei`). Claude Code 2.1.351 (live, 2026-12-17)
// sends it so to a model that takes no mid-conversation system message
// (folded into the last tool result); a model that takes them gets the
// text without the reminder tags, as its own block
// (providers.PlaceSystemMessages unwraps it).
const (
	midTurnPrefix = "<system-reminder>\nThe user sent a new message while you were working:\n"
	midTurnSuffix = "\n\nThis is how sxh surfaces messages the user sends mid-turn — within the running turn, " +
		"often alongside the next tool result, rather than as a separate conversation turn. " +
		"Address the message above as you continue this turn.\n</system-reminder>"
)

// MidTurnParts are the texts around the user's words in MidTurnText.
func MidTurnParts() (before, after string) { return midTurnPrefix, midTurnSuffix }

// MidTurnText is the model-visible text of a prompt delivered mid-turn.
func MidTurnText(text string) string { return midTurnPrefix + text + midTurnSuffix }

// MidTurnMessage is the provider message of a prompt delivered mid-turn
// (a user message; it follows the tool results of the round).
func MidTurnMessage(text string) providers.Message {
	return providers.Message{Role: providers.RoleUser,
		Blocks: []providers.ContentBlock{providers.TextBlock{Text: MidTurnText(text)}}}
}

// ImageSourceText is the text block that follows the images of a prompt
// that starts a turn, one per image saved to a file: Claude Code 2.1.351's
// "[Image: source: <path>]" (live capture, D347-24).
func ImageSourceText(path string) string { return "[Image: source: " + path + "]" }

// InputImageBlock is the block of an image sent with a prompt; an image
// that cannot be sent (turn.InputImage.Error) is a text that says why.
func InputImageBlock(mediaType, data, problem string) providers.ContentBlock {
	if problem != "" {
		return providers.TextBlock{Text: tools.UnusableImageText(problem)}
	}
	return providers.ImageBlock{MediaType: mediaType, Data: data}
}

// InputImageSource names the file of an image sent with a prompt; Claude
// Code 2.1.354 writes it without the colon when the model did not get
// the picture.
func InputImageSource(path, problem string) string {
	if problem != "" {
		return "[Image source: " + path + "]"
	}
	return ImageSourceText(path)
}

// ImagesSavedNote is the mid-conversation system message that follows a
// prompt with images taken while the model works: the files the images
// were saved to (Claude Code 2.1.351, live capture, D347-24). "" without
// paths.
func ImagesSavedNote(paths []string) string {
	switch len(paths) {
	case 0:
		return ""
	case 1:
		return `The attached image is also saved at "` + paths[0] + `". Use this file path only if a task needs the image file itself ` +
			"(for example, copying it into a file you are creating) — the image is already visible to you, so do not read the file just to view it."
	}
	q := make([]string, len(paths))
	for i, p := range paths {
		q[i] = `"` + p + `"`
	}
	return fmt.Sprintf("The %d attached images, in display order, are also saved at %s. ", len(paths), strings.Join(q, " ")) +
		"Use these file paths only if a task needs the image files themselves (for example, copying them into a file you are creating) — " +
		"the images are already visible to you, so do not read the files just to view them."
}
