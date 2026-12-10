package app

// Mods (area 5): the conversation's mods rows. A dim `∷ <plugin>: <text>`
// notice row (load, reload and failure lines, `$.ui.log`, a skipped
// hook), the Welcome site in place of the logo block, and the rows mods
// placed with `$.ui.place`.

import (
	"encoding/json"
	"sync"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/mods"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// modsRows holds drawings of transcript sites by key and width, for the
// transcript's renderers (which see no Model).
var modsRows = struct {
	sync.Mutex
	m map[string]modsDrawn
}{m: map[string]modsDrawn{}}

type modsDrawn struct {
	w    int
	rows []string
}

func putModsRows(key string, w int, rows []string) {
	modsRows.Lock()
	modsRows.m[key] = modsDrawn{w, rows}
	modsRows.Unlock()
	transcript.RedrawMods()
}

func getModsRows(key string, w int) ([]string, bool) {
	modsRows.Lock()
	defer modsRows.Unlock()
	d, ok := modsRows.m[key]
	if !ok || d.w != w {
		return nil, false
	}
	return d.rows, true
}

func dropModsRows(key string) {
	modsRows.Lock()
	_, had := modsRows.m[key]
	delete(modsRows.m, key)
	modsRows.Unlock()
	if had {
		transcript.RedrawMods()
	}
}

func init() {
	// `∷ <plugin>: <text>`: the glyph grey, the text grey italics,
	// continuation rows indented two (live-captures §1.4).
	transcript.RegisterItemRenderer(itemModNotice, func(it *state.Item, c transcript.RenderCtx) []string {
		var n daemonlink.ModsNotice
		if json.Unmarshal(it.Content, &n) != nil {
			return nil
		}
		text := n.Text
		if n.Plugin != "" {
			text = n.Plugin + ": " + text
		}
		return transcript.NoticeRow(text, c)
	})
	// A placed row: what the plugin's Placed drawing answered.
	transcript.RegisterItemRenderer(itemModPlaced, func(it *state.Item, c transcript.RenderCtx) []string {
		var p daemonlink.ModsPlaced
		if json.Unmarshal(it.Content, &p) != nil {
			return nil
		}
		rows, _ := getModsRows("placed:"+p.RequestID, c.W)
		return rows
	})
	transcript.WelcomeOverride = func(w int) ([]string, bool) { return getModsRows("welcome", w) }
}

// welcomeSite is the Welcome site's request: a mod's tree replaces the
// logo block (capture 53).
func (m *Model) welcomeSite(cw int) (siteReq, bool) {
	if !modsOf(m).st.Hooked(siteWelcome) {
		dropModsRows("welcome")
		return siteReq{}, false
	}
	h := m.o.Header
	props := map[string]any{"version": h.Version, "model": h.Model, "cwd": h.Cwd}
	return m.site(siteWelcome, "", "", props, &daemonlink.ModsViewport{Columns: cw, Rows: m.h, IsFullscreen: true}), true
}

// placedSites are the Placed rows of the conversation.
func (m *Model) placedSites(cw int) []siteReq {
	if !modsOf(m).st.Hooked(sitePlaced) {
		return nil
	}
	var out []siteReq
	for _, it := range m.s.Items() {
		if it.Type != itemModPlaced {
			continue
		}
		var p daemonlink.ModsPlaced
		if json.Unmarshal(it.Content, &p) != nil {
			continue
		}
		out = append(out, m.site(sitePlaced, p.RequestID, p.Plugin, map[string]any{"plugin": p.Plugin, "id": p.ID},
			&daemonlink.ModsViewport{Columns: cw, Rows: m.h, IsFullscreen: true}))
	}
	return out
}

// modsTranscriptSites draws the answered transcript sites into the
// rows the transcript's renderers read.
func (m *Model) modsTranscriptSites(cw int) {
	if s, ok := m.welcomeSite(cw); ok {
		if a := m.answer(s); a != nil && a.Tree != nil {
			d := mods.Draw(a.Tree, cw, 0, m.modsCtx(a.Plugin, mods.Site{Plugin: a.Plugin, Component: siteWelcome}))
			putModsRows("welcome", cw, modsTrimRows(d.Lines))
		} else {
			dropModsRows("welcome")
		}
	}
	for _, s := range m.placedSites(cw) {
		if a := m.answer(s); a != nil && a.Tree != nil {
			d := mods.Draw(a.Tree, cw, 0, m.modsCtx(s.key.Plugin, mods.Site{Plugin: s.key.Plugin, Component: sitePlaced, RequestID: s.key.RequestID}))
			putModsRows("placed:"+s.key.RequestID, cw, modsTrimRows(d.Lines))
		}
	}
}

// trimRows drops the drawing's trailing blank cells on each row.
func modsTrimRows(rows []string) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = modsTrimRight(r)
	}
	return out
}

func modsTrimRight(s string) string {
	for len(s) > 0 && s[len(s)-1] == ' ' {
		s = s[:len(s)-1]
	}
	return s
}
