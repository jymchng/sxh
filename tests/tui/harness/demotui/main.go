// Command demotui is a tiny bubbletea v2 program the harness tests itself
// against, so the harness is verified independently of sxh-tui. It uses
// the terminal the way sxh-tui does: alternate screen, kitty keyboard,
// bracketed paste, mouse reporting, a window title, resize handling,
// streamed output and a double Ctrl+C exit.
//
// It reports what it receives in plain text:
//
//	demo-tui size=80x24 mode=default
//	wide: 中文 ok|
//	key=shift+tab  paste="..."  mouse=wheelup@3,4  kitty=on
//	> typed input
//
// Enter submits the input: "exit N" quits with status N, anything else
// streams a canned reply word by word.
package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type tickMsg struct{}

type model struct {
	w, h     int
	input    string
	lines    []string
	mode     int
	streamed string
	stream   []string
	ctrlC    int
	lastKey  string
	paste    string
	mouse    string
	kitty    bool
	code     int
}

var modes = []string{"default", "acceptEdits", "plan"}

const reply = "Hello from the demo model, streaming word by word"

func (m model) Init() tea.Cmd { return nil }

func tick() tea.Cmd {
	return tea.Tick(time.Millisecond, func(time.Time) tea.Msg { return tickMsg{} })
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case tea.KeyboardEnhancementsMsg:
		m.kitty = true
	case tickMsg:
		if len(m.stream) > 0 {
			m.streamed += m.stream[0]
			m.stream = m.stream[1:]
			if len(m.stream) == 0 {
				m.lines = append(m.lines, "assistant: "+m.streamed)
				m.streamed = ""
				return m, nil
			}
			return m, tick()
		}
	case tea.MouseWheelMsg:
		mm := msg.Mouse()
		m.mouse = fmt.Sprintf("%s@%d,%d", mm.Button, mm.X, mm.Y)
	case tea.MouseClickMsg:
		mm := msg.Mouse()
		m.mouse = fmt.Sprintf("click-%s@%d,%d", mm.Button, mm.X, mm.Y)
	case tea.MouseReleaseMsg:
		mm := msg.Mouse()
		m.mouse = fmt.Sprintf("release@%d,%d", mm.X, mm.Y)
	case tea.PasteMsg:
		m.paste = msg.Content
		m.input += msg.Content
	case tea.KeyPressMsg:
		key := msg.String()
		m.lastKey = key
		if key != "ctrl+c" {
			m.ctrlC = 0
		}
		switch key {
		case "ctrl+c":
			m.ctrlC++
			if m.ctrlC >= 2 {
				return m, tea.Quit
			}
		case "shift+tab":
			m.mode = (m.mode + 1) % len(modes)
		case "shift+enter", "alt+enter", "ctrl+j":
			m.input += "\n"
		case "enter":
			in := m.input
			m.input = ""
			if rest, ok := strings.CutPrefix(in, "exit "); ok {
				m.code, _ = strconv.Atoi(strings.TrimSpace(rest))
				return m, tea.Quit
			}
			m.lines = append(m.lines, "> "+in)
			m.stream = strings.SplitAfter(reply, " ")
			return m, tick()
		case "backspace":
			if r := []rune(m.input); len(r) > 0 {
				m.input = string(r[:len(r)-1])
			}
		default:
			if msg.Text != "" {
				m.input += msg.Text
			}
		}
	}
	return m, nil
}

func (m model) View() tea.View {
	var b strings.Builder
	fmt.Fprintf(&b, "demo-tui size=%dx%d mode=%s\n", m.w, m.h, modes[m.mode])
	b.WriteString("wide: 中文 ok|\n")
	b.WriteString("emoji: 👍 ⚠️ 👨‍👩‍👧 done|\n")
	fmt.Fprintf(&b, "key=%s paste=%q mouse=%s", m.lastKey, m.paste, m.mouse)
	if m.kitty {
		b.WriteString(" kitty=on")
	}
	b.WriteString("\n")
	for _, l := range m.lines {
		b.WriteString(l + "\n")
	}
	if m.streamed != "" {
		b.WriteString("assistant: " + m.streamed + "▌\n")
	}
	if m.ctrlC == 1 {
		b.WriteString("Press Ctrl+C again to exit\n")
	}
	b.WriteString("❯ " + strings.ReplaceAll(m.input, "\n", "⏎"))
	content := b.String()
	if m.w > 0 {
		content = ansi.Wrap(content, m.w, " ")
	}
	v := tea.NewView(content)
	v.AltScreen = os.Getenv("DEMO_INLINE") != "1"
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = "demo-tui " + modes[m.mode]
	return v
}

func main() {
	final, err := tea.NewProgram(model{}).Run()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("demo-tui exited cleanly")
	if m, ok := final.(model); ok && m.code != 0 {
		os.Exit(m.code)
	}
}
