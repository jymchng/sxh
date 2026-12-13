package nouns

import (
	"context"
	"encoding/base64"
	"fmt"
	"math"
	"strings"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/events"
	"github.com/sxh-io/sxh/internal/mods/host"
)

// $.prompt.media and $.prompt.suggest (Claude Code 2.1.346, live:
// docs/cc-parity/captures/cc-2.1.346/mods-host-api).

// mediaSlice is how many bytes of an item one call answers: 4 MiB, cut
// to whole base64 groups so the slices' strings join into the item's.
const mediaSlice = (4 << 20) / 3 * 3

const promptMediaUsage = "takes { id, offset? }"

// promptMedia is $.prompt.media: the engine's own read, no event.
func promptMedia(c *host.Call) (host.Value, error) {
	o, ok := arg(c, 0).(*jsrt.Object)
	if !ok {
		return nil, fmt.Errorf(promptMediaUsage)
	}
	id, ok := field(o, "id").(string)
	if !ok || id == "" {
		return nil, fmt.Errorf(promptMediaUsage)
	}
	offset := 0
	if v, has := o.Get("offset"); has && !isUndef(v) {
		f, isNum := v.(float64)
		if !isNum || f < 0 || f != math.Trunc(f) {
			return nil, fmt.Errorf("offset is a whole number of bytes, 0 or more")
		}
		offset = int(f)
	}
	const none = "no prompt.submit in flight carries an attachment under that id"
	var item *events.Attachment
	if c.Dispatch.Event == "prompt.submit" {
		if a, ok := events.FlightMedia(c.Session.ID, id); ok {
			item = &a
		}
	}
	if item == nil {
		return host.Deny(none), nil
	}
	if item.Unreadable != "" {
		return jsrt.NewObject("unreadable", item.Unreadable), nil
	}
	data, err := base64.StdEncoding.DecodeString(item.Data)
	if err != nil {
		return jsrt.NewObject("unreadable", "the item's bytes do not decode"), nil
	}
	if offset >= len(data) {
		return host.Deny(fmt.Sprintf("offset %d is at or past the item's %d bytes", offset, len(data))), nil
	}
	end := min(offset+mediaSlice, len(data))
	typ := item.Type
	if typ == "" {
		typ = "image"
	}
	r := jsrt.NewObject("type", typ, "mediaType", item.MediaType,
		"base64", base64.StdEncoding.EncodeToString(data[offset:end]), "size", float64(len(data)))
	if end < len(data) {
		r.Set("next", float64(end))
	}
	return r, nil
}

// promptSuggestInput builds prompt.suggest's e for a plugin's
// $.prompt.suggest({ text }): the origin is the calling plugin.
func promptSuggestInput(c *host.Call) (host.Value, error) {
	o, ok := arg(c, 0).(*jsrt.Object)
	if !ok {
		return nil, fmt.Errorf("takes { text }")
	}
	text, ok := field(o, "text").(string)
	if !ok {
		return nil, fmt.Errorf("takes { text }")
	}
	return jsrt.NewObject("text", text, "origin", jsrt.NewObject("kind", "plugin", "name", c.Mod.Name)), nil
}

// promptSuggest raises prompt.suggest through the other plugins' hooks;
// beneath them the client shows the text dim in the empty box.
func promptSuggest(c *host.Call) (host.Value, error) {
	return c.Raise(host.Event{Name: "prompt.suggest", Input: c.Input, Core: func(ctx context.Context, e host.Value) (host.Value, error) {
		none := jsrt.NewObject("isShown", false)
		if strings.TrimSpace(jsrt.StringField(e, "text")) == "" {
			return none, nil // a blank text cannot show
		}
		cc := *c
		cc.Ctx, cc.Input = ctx, e
		v, err := clientAnswer(&cc, "prompt.suggest", none)
		if err != nil {
			return none, nil
		}
		if b, ok := field(v, "isShown").(bool); ok {
			return jsrt.NewObject("isShown", b), nil
		}
		return none, nil
	}})
}

func validateSuggested(r host.Value) error {
	if _, ok := field(r, "isShown").(bool); !ok {
		return fmt.Errorf("isShown is not a boolean")
	}
	return nil
}

func init() {
	host.RegisterEvent(host.EventSpec{Name: "prompt.suggest", Pinned: []string{"origin"}, Validate: validateSuggested})
}
