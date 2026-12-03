package app

import (
	"encoding/base64"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// Full tool output on expand (REND-07). A tool result item holds the
// model-visible excerpt of a large output; the daemon keeps the whole
// output as an artifact. When such a call is drawn expanded (ctrl+o, a
// click on the block, transcript mode) the app pages the artifact in with
// artifact.get and the transcript shows it in place of the excerpt.
// Collapsed calls never fetch.

const (
	// fullOutputPage is the artifact.get page size.
	fullOutputPage = 256 << 10
	// fullOutputMax bounds what one call may hold in memory; larger
	// outputs stop there with a "cut at" row.
	fullOutputMax = 8 << 20
	// fullOutputParallel bounds the fetches running at once.
	fullOutputParallel = 2
)

type fullOutputState struct{ running int }

// fullOutputCheckMsg asks for a fetch check after the frame that follows
// an input: the key or click that expands a block is handled before that
// frame is drawn, and an idle program may get no further message.
type fullOutputCheckMsg struct{}

// fullOutputCheckDelay is after the next frame at the lowest frame rate.
const fullOutputCheckDelay = 100 * time.Millisecond

func init() {
	RegisterUpdateHook(func(m *Model, msg tea.Msg) tea.Cmd {
		cmd := m.fetchFullOutputs()
		switch msg.(type) {
		case tea.KeyPressMsg, tea.MouseReleaseMsg, tea.MouseWheelMsg, tea.WindowSizeMsg:
			if m.s != nil && m.o.Link != nil && m.gate("artifacts_read") {
				sched := m.ticker.Schedule // tests drive time themselves
				if sched == nil {
					sched = tea.Tick
				}
				return tea.Batch(cmd, sched(fullOutputCheckDelay, func(time.Time) tea.Msg { return fullOutputCheckMsg{} }))
			}
		}
		return cmd
	})
}

// fetchFullOutputs starts the fetches the last drawn frame asks for.
func (m *Model) fetchFullOutputs() tea.Cmd {
	if m.s == nil || m.o.Link == nil || !m.gate("artifacts_read") {
		return nil
	}
	fs := feature[fullOutputState](m, "partr.fulloutput")
	if fs.running >= fullOutputParallel {
		return nil
	}
	var cmds []tea.Cmd
	for _, rq := range m.tr.WantFullOutputs(m.s) {
		if fs.running >= fullOutputParallel {
			break
		}
		fs.running++
		m.tr.Sync(m.s, m.s.SetToolFull(rq.CallID, state.FullLoading, "", "", false))
		cmds = append(cmds, m.fetchFullOutput(rq.CallID, rq.ArtifactID))
	}
	return tea.Batch(cmds...)
}

func (m *Model) fetchFullOutput(callID, artifactID string) tea.Cmd {
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return async(func() func(*Model) tea.Cmd {
		var buf []byte
		var offset int64
		cut := false
		var failed error
		for {
			var page struct {
				Length   int64  `json:"length"`
				Encoding string `json:"encoding"`
				Data     string `json:"data"`
				EOF      bool   `json:"eof"`
			}
			err := callInto(link, ctx, "artifact.get", map[string]any{"artifact_id": artifactID, "offset": offset, "max_bytes": fullOutputPage}, &page)
			if err != nil {
				failed = err
				break
			}
			if page.Encoding == "base64" {
				raw, derr := base64.StdEncoding.DecodeString(page.Data)
				if derr != nil {
					failed = derr
					break
				}
				// Pages split anywhere: a rune may straddle two, so the
				// bytes are joined first and repaired once at the end.
				buf = append(buf, raw...)
			} else {
				buf = append(buf, page.Data...)
			}
			offset += page.Length
			if page.EOF || page.Length <= 0 {
				break
			}
			if len(buf) >= fullOutputMax {
				cut = true
				break
			}
		}
		text := strings.ToValidUTF8(string(buf), string(utf8.RuneError))
		return func(m *Model) tea.Cmd {
			fs := feature[fullOutputState](m, "partr.fulloutput")
			if fs.running > 0 {
				fs.running--
			}
			if m.s == nil || m.s.ID() != sid {
				return nil
			}
			if failed != nil {
				m.tr.Sync(m.s, m.s.SetToolFull(callID, state.FullFailed, "", rpcErrText(failed), false))
			} else {
				m.tr.Sync(m.s, m.s.SetToolFull(callID, state.FullLoaded, text, "", cut))
			}
			return nil
		}
	})
}
