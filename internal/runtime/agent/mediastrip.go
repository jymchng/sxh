package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
)

// A picture or a document the API refuses is taken out of the
// conversation and the request is sent again (Claude Code 2.1.346's
// "retry:media-strip"; capture docs/cc-parity/captures/cc-2.1.346/media):
//
//   - an error that names the block (messages.N.content.M.image.source…)
//     removes that block only; a second refusal in the same call removes
//     the next one;
//   - an error without a location removes every block of its kind;
//   - the block is replaced, in place, by a text that says why;
//   - the turn gets one notice, a system item of kind "api_error" with
//     api_error "media_removed".
//
// The removal is durable: the system item lists the removed blocks by
// the hash of their data, and every later view of the conversation
// leaves them out (applyRemovals).

// MaxMediaStrips bounds the removals of one model call.
const MaxMediaStrips = 20

// APIErrorMediaRemoved is the api_error of the notice.
const APIErrorMediaRemoved = "media_removed"

// MediaRemovedBlockText is the text that replaces a removed picture or
// document; reason is the API's message.
func MediaRemovedBlockText(kind, reason string) string {
	if kind == providers.MediaDocument {
		return "[Document removed: the API could not process this document (" + reason + "). Do not retry reading it. If you need to inspect it, use a shell command instead.]"
	}
	return "[Image removed: the API could not process this image (" + reason + "). Do not retry reading it. If you need to inspect it, use a shell command instead.]"
}

// mediaRemoval names one removed block in the notice item.
type mediaRemoval struct {
	Kind   string `json:"kind"`
	SHA256 string `json:"sha256"`
	Reason string `json:"reason"`
}

func mediaHash(data string) string {
	sum := sha256.Sum256([]byte(data))
	return hex.EncodeToString(sum[:])
}

// mediaPathPrefix is the location an API message starts with
// ("messages.1.content.0.image.source.base64.data: ").
var mediaPathPrefix = regexp.MustCompile(`^messages[.\[]\S*:\s+`)

// mediaReason is the API's message without the location.
func mediaReason(r providers.MediaRefusal) string {
	return mediaPathPrefix.ReplaceAllString(r.Reason, "")
}

// mediaReasonParam is api_error_params.media_reason.
func mediaReasonParam(r providers.MediaRefusal) string {
	switch {
	case r.UnsupportedByModel:
		return "unsupported_by_model"
	case r.Budget:
		return "media_budget"
	}
	return "unprocessable"
}

// refusedMedia lists the blocks of req the refusal r is about: the one
// it names when the provider can tell which that is, else every block
// of its kind (of both kinds when the request carried too much media).
func refusedMedia(ctx context.Context, p providers.Provider, req providers.Request, r providers.MediaRefusal) []mediaRemoval {
	type media struct{ kind, data string }
	var all []media
	for _, m := range req.Messages {
		for _, b := range m.Blocks {
			switch tb := b.(type) {
			case providers.ImageBlock:
				all = append(all, media{providers.MediaImage, tb.Data})
			case providers.ToolResultBlock:
				for _, part := range tb.Parts {
					if part.Type == providers.MediaImage || part.Type == providers.MediaDocument {
						all = append(all, media{part.Type, part.Data})
					}
				}
			}
		}
	}
	reason := mediaReason(r)
	if loc, ok := p.(providers.MediaLocator); ok && r.Located {
		if n, ok := loc.LocateMedia(ctx, req, r); ok && n < len(all) {
			return []mediaRemoval{{Kind: all[n].kind, SHA256: mediaHash(all[n].data), Reason: reason}}
		}
	}
	var out []mediaRemoval
	seen := map[string]bool{}
	for _, m := range all {
		if m.kind != r.Kind && !r.Budget {
			continue
		}
		if h := mediaHash(m.data); !seen[h] {
			seen[h] = true
			out = append(out, mediaRemoval{Kind: m.kind, SHA256: h, Reason: reason})
		}
	}
	return out
}

// WithoutRefusedMedia is req's messages without the pictures or
// documents err says the API refuses, for a request that is not a turn's
// (a compaction); false when err is no such refusal or there is none.
func WithoutRefusedMedia(ctx context.Context, p providers.Provider, req providers.Request, err error) ([]providers.Message, bool) {
	r, ok := providers.ClassifyMediaRefusal(err)
	if !ok {
		return nil, false
	}
	if r.UnsupportedByModel && r.Kind == providers.MediaImage {
		return providers.WithoutImages(req.Messages)
	}
	removed := map[string]mediaRemoval{}
	for _, m := range refusedMedia(ctx, p, req, r) {
		removed[m.SHA256] = m
	}
	return applyRemovals(removed, append([]providers.Message(nil), req.Messages...)), len(removed) > 0
}

// stripRefusedMedia records the removal of the media the refusal is
// about (false when the request holds none). notice is false after the
// turn's first removal: Claude Code shows one notice a turn.
func (l *Loop) stripRefusedMedia(ctx context.Context, cs *CallState, tr TurnRequest, r providers.MediaRefusal, notice, interactive bool) (bool, error) {
	if r.UnsupportedByModel && r.Kind == providers.MediaImage {
		if _, some := providers.WithoutImages(cs.Request.Messages); !some {
			return false, nil
		}
		return true, l.commitNotice(ctx, tr, map[string]any{
			"text": providers.ModelNoImagesText, "level": "glyph_notice", "kind": "api_error",
			"error": "invalid_request", "api_error": APIErrorMediaRemoved,
			"api_error_params":  map[string]any{"media": r.Kind, "media_reason": mediaReasonParam(r)},
			"images_refused_by": cs.Request.Model,
		})
	}
	removed := refusedMedia(ctx, cs.Provider, *cs.Request, r)
	if len(removed) == 0 {
		return false, nil
	}
	content := map[string]any{"kind": "media_removed", "media_removed": removed}
	if notice {
		params := map[string]any{"media_reason": mediaReasonParam(r)}
		if !r.Budget {
			params["media"] = r.Kind
		}
		content = map[string]any{
			"text": providers.MediaRemovedText(r.Kind, interactive), "level": "glyph_notice", "kind": "api_error",
			"error": "invalid_request", "api_error": APIErrorMediaRemoved, "api_error_params": params,
			"media_removed": removed,
		}
	}
	return true, l.commitNotice(ctx, tr, content)
}

// commitNotice stores the system item of a media removal.
func (l *Loop) commitNotice(ctx context.Context, tr TurnRequest, content map[string]any) error {
	item, err := conversation.New(tr.SessionID, tr.TurnID, conversation.System, mustJSON(content))
	if err != nil {
		return err
	}
	if err := l.store.CommitMessage(ctx, tr.SessionID, tr.TurnID, item); err != nil {
		return fmt.Errorf("agent: persist media removal: %w", err)
	}
	return nil
}

// imagesRefusedBy is the model a system item says refused the
// conversation's images (providers.LeaveOutImages).
func imagesRefusedBy(it conversation.Item) string {
	var c struct {
		Model string `json:"images_refused_by"`
	}
	if it.Type != conversation.System || it.Decode(&c) != nil {
		return ""
	}
	return c.Model
}

// mediaRemovalsOf returns the media removals a system item records.
func mediaRemovalsOf(it conversation.Item) []mediaRemoval {
	if it.Type != conversation.System {
		return nil
	}
	var c struct {
		Removed []mediaRemoval `json:"media_removed"`
	}
	if it.Decode(&c) != nil {
		return nil
	}
	return c.Removed
}

// applyRemovals replaces the removed pictures and documents in messages
// (changed messages get new block slices; the blocks are not changed in
// place).
func applyRemovals(removed map[string]mediaRemoval, messages []providers.Message) []providers.Message {
	if len(removed) == 0 {
		return messages
	}
	for mi, m := range messages {
		var blocks []providers.ContentBlock // a changed copy of m.Blocks
		set := func(i int, b providers.ContentBlock) {
			if blocks == nil {
				blocks = append([]providers.ContentBlock(nil), m.Blocks...)
			}
			blocks[i] = b
		}
		for bi, b := range m.Blocks {
			switch tb := b.(type) {
			case providers.ImageBlock:
				if r, ok := removed[mediaHash(tb.Data)]; ok {
					set(bi, providers.TextBlock{Text: MediaRemovedBlockText(r.Kind, r.Reason)})
				}
			case providers.ToolResultBlock:
				var parts []providers.ResultPart
				for pi, part := range tb.Parts {
					if part.Type != providers.MediaImage && part.Type != providers.MediaDocument {
						continue
					}
					if r, ok := removed[mediaHash(part.Data)]; ok {
						if parts == nil {
							parts = append([]providers.ResultPart(nil), tb.Parts...)
						}
						parts[pi] = providers.ResultPart{Type: "text", Text: MediaRemovedBlockText(r.Kind, r.Reason)}
					}
				}
				if parts != nil {
					tb.Parts = parts
					set(bi, tb)
				}
			}
		}
		if blocks != nil {
			messages[mi].Blocks = blocks
		}
	}
	return messages
}
