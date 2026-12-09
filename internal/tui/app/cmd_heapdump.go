package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/heapdump"
	"github.com/sxh-io/sxh/internal/tui/commands"
)

// /heapdump (CMD-43; hidden, as in Claude Code 2.1.337: "Dump the JS
// heap to the Desktop; on Linux with no Desktop folder, the home
// directory"). Claude Code writes <session>.heapsnapshot and
// <session>-diagnostics.json and answers with both paths, the memory
// split with its leak indicators and how to open the snapshot. sxh is
// two Go processes, so the dump is a pprof heap profile of each: this
// client's, and sxh-daemon's when it offers runtime.heapdump (feature
// heap_dump), written by the daemon in its own user's folder.
//
//	❯ /heapdump
//	  ⎿  ~/Desktop/<session>.heap.pprof
//	     ~/Desktop/<session>-diagnostics.json
//
//	     RSS 0.12 GB (peak 0.12 GB) — most memory is outside the Go heap (NOT in the .pprof)
//	       Go heap            0.01 GB  in profile
//	       …
//
//	     Open a .pprof file with `go tool pprof` to inspect what holds the memory.
//
// A failure is Claude Code's "Couldn't create heap dump: <why>".

// featureHeapDump is runtime.heapdump.
const featureHeapDump = "heap_dump"

// heapdumpWrite writes this process's dump (tests replace it).
var heapdumpWrite = func(home, name, version string) (heapdump.Result, error) {
	return heapdump.Write(heapdump.Dir(home), name, "sxh", version)
}

type daemonHeapdump struct {
	HeapPath string `json:"heap_path"`
	DiagPath string `json:"diag_path"`
	Report   string `json:"report"`
}

func init() {
	commands.Register(&commands.Command{
		Name:        "heapdump",
		Description: "Dump the heap to the Desktop; on Linux with no Desktop folder, the home directory",
		Hidden:      true,
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.runHeapdump(args)
		},
	})
}

func (m *Model) runHeapdump(args string) tea.Cmd {
	name := m.sid()
	home, ver := m.o.Term.Home, m.o.Version
	withDaemon := m.gate(featureHeapDump)
	link, ctx := m.o.Link, m.ctx
	return func() tea.Msg {
		own, err := heapdumpWrite(home, name, ver)
		var dm *daemonHeapdump
		var derr error
		if err == nil && withDaemon {
			var d daemonHeapdump
			if derr = link.Call(ctx, "runtime.heapdump", map[string]any{"name": name}, &d); derr == nil {
				dm = &d
			}
		}
		return later(func(m *Model) tea.Cmd {
			if err != nil {
				text := "Couldn't create heap dump: " + err.Error()
				return m.record("heapdump", args, text, recUser, noticeFallback(text))
			}
			lines := []string{own.HeapPath, own.DiagPath, "", heapdump.Report(own.Diagnostics)}
			switch {
			case dm != nil:
				lines = append(lines, "", "sxh-daemon:", dm.HeapPath, dm.DiagPath, "", dm.Report)
			case derr != nil:
				lines = append(lines, "", "sxh-daemon: Couldn't create heap dump: "+errText(derr))
			}
			lines = append(lines, "", heapdump.Advice)
			text := strings.Join(lines, "\n")
			return m.record("heapdump", args, text, recUser, noticeFallback(text))
		})
	}
}
