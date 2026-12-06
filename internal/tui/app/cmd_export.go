package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// /export [file] (CMD-20, SESS-18) and /copy [N] (CMD-21, TERM-07).
// /export asks sxh-daemon for the conversation (session.export) and writes it
// to a local file or the clipboard. /copy copies the markdown source of
// the last (or Nth-latest) reply, or one of its code blocks. The
// clipboard is OSC 52 (through the terminal) plus a native tool
// (wl-copy, xclip, pbcopy; the tmux buffer only inside tmux).

// nativeCopy copies with a native tool; tests replace it.
var nativeCopy = func(s string) error { return term.CopyNative(term.OSEnv, s) }

// nativeCopyMethod copies with a native tool (or the tmux buffer) and
// says which (the /export record names it); tests replace it.
var nativeCopyMethod = func(s string) (term.CopyMethod, error) { return term.Copy(term.OSEnv, s) }

func init() {
	commands.Register(&commands.Command{
		Name: "export", ArgHint: "[file]", Description: "Export the conversation to a file or the clipboard",
		Gate: string(daemonlink.GateExport),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			if f := strings.TrimSpace(args); f != "" {
				return m.exportTo(f)
			}
			return m.exportMenu()
		},
	})
	commands.Register(&commands.Command{
		Name: "copy", ArgHint: "[N]", Description: "Copy the last reply (or the Nth-latest) to the clipboard",
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.copyReply(strings.TrimSpace(args))
		},
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(exportCopiedMsg); ok {
			return func(m *Model, msg tea.Msg) tea.Cmd {
				c := msg.(exportCopiedMsg)
				switch {
				case c.err == nil:
					m.toast(c.what+" copied to clipboard", 4*time.Second)
				case errors.Is(c.err, term.ErrNoClipboardTool):
					m.toast(c.what+" sent to the terminal clipboard (OSC 52) · if nothing was copied, your terminal does not support it", 6*time.Second)
				default:
					m.toast("Copy failed: "+c.err.Error(), 6*time.Second)
				}
				return nil
			}
		}
		return nil
	})
}

// exportCopiedMsg reports the native copy result.
type exportCopiedMsg struct {
	what string
	err  error
}

// copyText puts text on the clipboard: OSC 52 through the terminal and a
// native tool off the Update loop.
func copyText(text, what string) tea.Cmd {
	return tea.Batch(tea.SetClipboard(text), func() tea.Msg {
		return exportCopiedMsg{what: what, err: nativeCopy(text)}
	})
}

// exportFormat picks the export format from a file name.
func exportFormat(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".md", ".markdown":
		return "markdown"
	case ".jsonl", ".ndjson":
		return "jsonl"
	}
	return "text"
}

var (
	exportSlugDrop = regexp.MustCompile(`[^a-z0-9\s-]`)
	exportSlugWS   = regexp.MustCompile(`\s+`)
	exportSlugDash = regexp.MustCompile(`-+`)
)

// defaultExportName is Claude Code's default export file name:
// <YYYY-MM-DD-HHMMSS>-<slug of the first prompt>.txt, or
// conversation-<YYYY-MM-DD-HHMMSS>.txt without a prompt.
func (m *Model) defaultExportName() string {
	ts := m.now.Format("2006-01-02-150405")
	first := ""
	// The first user message: a prompt, or a "!" command, which Claude
	// Code stores as "<bash-input>cmd</bash-input>" and slugs as it is
	// (so "!cd /tmp" names the file "…-bash-inputcd-tmpbash-input.txt").
	for _, it := range m.s.Items() {
		if it.Type == state.ItemUser {
			first = strings.TrimSpace(it.Text())
			break
		}
		if it.Type == state.ItemUserShell {
			first = strings.TrimSpace("<bash-input>" + userShellOf(it).Command + "</bash-input>")
			break
		}
	}
	if r := []rune(first); len(r) > 50 {
		first = string(r[:49]) + "…"
	}
	slug := exportSlugDrop.ReplaceAllString(strings.ToLower(first), "")
	slug = exportSlugDash.ReplaceAllString(exportSlugWS.ReplaceAllString(slug, "-"), "-")
	slug = strings.Trim(slug, "-")
	if slug == "" {
		return "conversation-" + ts + ".txt"
	}
	return ts + "-" + slug + ".txt"
}

func (m *Model) exportMenu() tea.Cmd {
	opts := []dialogs.Option{
		{Label: "Copy to clipboard", Detail: "Copy the conversation to your system clipboard", Value: "clipboard"},
		{Label: "Save to file", Detail: "Save the conversation to a file in the current directory", Value: "file"},
	}
	sel := dialogs.NewSelect(opts)
	sel.HideIndexes, sel.DetailColumn = true, true
	return m.Push(&kit.Menu{
		PaneID: "export", Heading: "Export conversation",
		Sel:  sel,
		Hint: "↑/↓ to navigate · Enter to select · Esc to cancel",
		Choose: func(o dialogs.Option) tea.Cmd {
			switch o.Value {
			case "clipboard":
				return tea.Batch(dialogs.Close("export", ""), m.exportClipboard())
			case "file":
				return tea.Batch(dialogs.Close("export", ""), m.exportFileInput(m.defaultExportName()))
			}
			return m.exportCancelled()
		},
		Cancel: func() tea.Cmd { return m.exportCancelled() },
	})
}

// exportCancelled closes the menu; Claude Code records "Export
// cancelled" as the command's output.
func (m *Model) exportCancelled() tea.Cmd {
	return tea.Batch(dialogs.Close("export", ""), m.exportReport("", "Export cancelled", func(m *Model) tea.Cmd {
		m.toast("Export cancelled", 4*time.Second)
		return nil
	}))
}

// exportReport keeps "/export [args]" and its outcome in the
// conversation, as Claude Code 2.1.336 does (all outcomes go to
// <local-command-stdout>, failures included); without the daemon
// feature, fallback shows it the old way.
func (m *Model) exportReport(args, text string, fallback func(m *Model) tea.Cmd) tea.Cmd {
	return m.recordLocalCommand("export", args, text, false, fallback)
}

// exportFileInput asks for the file name; Esc goes back to the menu.
func (m *Model) exportFileInput(name string) tea.Cmd {
	return m.Push(&kit.Input{
		InputID: "export-file", Heading: "Export conversation", Label: "File name: ", Field: name,
		Hint:   "Enter to save · Esc to go back",
		Submit: func(v string) tea.Cmd { return m.exportSave(v, true) },
		Cancel: func() tea.Cmd { return m.exportMenu() },
	})
}

// exportOverwrite asks before replacing an existing file (menu flow).
func (m *Model) exportOverwrite(name, path string) tea.Cmd {
	opts := []dialogs.Option{
		{Label: "No, change the name", Value: "no"},
		{Label: "Yes, overwrite", Value: "yes"},
	}
	back := func() tea.Cmd { return tea.Batch(dialogs.Close("export-overwrite", ""), m.exportFileInput(name)) }
	return m.Push(&kit.Menu{
		PaneID: "export-overwrite", Heading: "Overwrite this file?",
		Subtitle: []string{"  A file with this name is already there.", "  " + kit.Dim(m.env(), path)},
		Sel:      dialogs.NewSelect(opts),
		Hint:     "Enter to select · Esc to go back",
		Choose: func(o dialogs.Option) tea.Cmd {
			if o.Value == "yes" {
				return tea.Batch(dialogs.Close("export-overwrite", ""), m.exportWrite(path, true, ""))
			}
			return back()
		},
		Cancel: back,
	})
}

type exportResult struct {
	Format  string `json:"format"`
	Content string `json:"content"`
	Items   int    `json:"items"`
}

func (m *Model) export(format string, then func(m *Model, r exportResult) tea.Cmd) tea.Cmd {
	return call(m, "session.export", map[string]any{"session_id": m.sid(), "format": format}, func(m *Model, r exportResult, err error) tea.Cmd {
		if err != nil {
			return m.failed("export", err)
		}
		return then(m, r)
	})
}

// exportClipboard copies the conversation. With local command records
// the outcome is recorded in Claude Code's words (BIo and its hints);
// otherwise it is the toast /copy shows.
func (m *Model) exportClipboard() tea.Cmd {
	return m.export("text", func(m *Model, r exportResult) tea.Cmd {
		if !m.gate(string(GateLocalCommands)) {
			return copyText(r.Content, "Conversation")
		}
		content := r.Content
		return tea.Batch(tea.SetClipboard(content), func() tea.Msg {
			method, err := nativeCopyMethod(content)
			return later(func(m *Model) tea.Cmd {
				text := exportClipboardText(method, err)
				return m.exportReport("", text, noticeFallback(text))
			})
		})
	})
}

// exportClipboardText is Claude Code's "Conversation <how><hint>".
func exportClipboardText(method term.CopyMethod, err error) string {
	switch {
	case err == nil && method == term.CopyTmux:
		return "Conversation copied to tmux buffer · paste with prefix + ]"
	case err == nil:
		return "Conversation copied to clipboard"
	}
	// No native tool: OSC 52 went to the terminal (tea.SetClipboard).
	return "Conversation sent to your terminal's clipboard · if paste fails, /export to a file"
}

// errExportExists is Claude Code's refusal to replace a file.
var errExportExists = errors.New("the file already exists · run /export to overwrite it")

// exportPath resolves a file name as Claude Code does: "~/" is the home
// directory, a relative name is taken from the session's current
// directory (where its "!" commands run; "/cd" and "!cd" move it), and a
// name without an extension gets ".txt".
func (m *Model) exportPath(name string) string {
	path := name
	if filepath.Ext(path) == "" {
		path += ".txt"
	}
	if strings.HasPrefix(path, "~/") && m.o.Term.Home != "" {
		path = filepath.Join(m.o.Term.Home, path[2:])
	}
	if !filepath.IsAbs(path) {
		base := m.s.Cwd()
		if base == "" {
			base = m.o.Workspace
		}
		path = filepath.Join(base, path)
	}
	return path
}

// exportTo is "/export <file>": it never replaces an existing file.
func (m *Model) exportTo(name string) tea.Cmd { return m.exportSave(name, false) }

// exportArgs are the recorded arguments: the file name typed after
// "/export", none from the menu.
func exportArgs(name string, menu bool) string {
	if menu {
		return ""
	}
	return name
}

// exportSave saves to name; from the menu an existing file asks first.
func (m *Model) exportSave(name string, menu bool) tea.Cmd {
	path := m.exportPath(name)
	if menu {
		if _, err := os.Lstat(path); err == nil {
			return m.exportOverwrite(name, path)
		}
	}
	return m.exportWrite(path, false, exportArgs(name, menu))
}

// exportWrite fetches the export and writes it, creating missing parent
// directories. Without overwrite an existing file is refused; with it a
// symbolic link is still not followed. The file is written by this
// client, not by sxh-daemon. args are the recorded command arguments.
func (m *Model) exportWrite(path string, overwrite bool, args string) tea.Cmd {
	return m.export(exportFormat(path), func(m *Model, r exportResult) tea.Cmd {
		content := r.Content
		return func() tea.Msg {
			err := writeExport(path, content, overwrite)
			return later(func(m *Model) tea.Cmd {
				text := "Conversation exported to " + path
				if err != nil {
					text = "Couldn't export conversation: " + err.Error()
				}
				return m.exportReport(args, text, noticeFallback(text))
			})
		}
	})
}

func writeExport(path, content string, overwrite bool) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if overwrite {
		if fi, err := os.Lstat(path); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s is a symbolic link", path)
		}
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0o644)
	if errors.Is(err, os.ErrExist) {
		return errExportExists
	}
	if err != nil {
		return err
	}
	if _, err := f.WriteString(content); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// assistantReplies lists the assistant messages, newest first.
func assistantReplies(s *state.Session) []*state.Item {
	var out []*state.Item
	items := s.Items()
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Type == state.ItemAssistant && strings.TrimSpace(items[i].Text()) != "" {
			out = append(out, items[i])
		}
	}
	return out
}

// codeBlock is a fenced block of a reply.
type codeBlock struct {
	lang string
	body string
}

var fenceRe = regexp.MustCompile("(?m)^\\s*(```+|~~~+)\\s*([\\w+.-]*)[^\\n]*\\n")

// codeBlocks extracts fenced code blocks from markdown.
func codeBlocks(md string) []codeBlock {
	var out []codeBlock
	rest := md
	for {
		loc := fenceRe.FindStringSubmatchIndex(rest)
		if loc == nil {
			return out
		}
		fence := rest[loc[2]:loc[3]]
		lang := rest[loc[4]:loc[5]]
		after := rest[loc[1]:]
		endRe := regexp.MustCompile("(?m)^\\s*" + regexp.QuoteMeta(fence) + "\\s*$")
		end := endRe.FindStringIndex(after)
		if end == nil {
			out = append(out, codeBlock{lang, strings.TrimRight(after, "\n")})
			return out
		}
		out = append(out, codeBlock{lang, strings.TrimRight(after[:end[0]], "\n")})
		rest = after[end[1]:]
	}
}

// copyReply copies the Nth-latest reply; with code blocks it asks which
// part to copy.
func (m *Model) copyReply(arg string) tea.Cmd {
	n := 1
	if arg != "" {
		v, err := strconv.Atoi(arg)
		if err != nil || v < 1 {
			m.toast("Usage: /copy [N] · N counts replies back from the latest (1 = latest)", 5*time.Second)
			return nil
		}
		n = v
	}
	replies := assistantReplies(m.s)
	if len(replies) == 0 {
		m.toast("No reply to copy yet", 4*time.Second)
		return nil
	}
	if n > len(replies) {
		m.toast(fmt.Sprintf("Only %d repl%s in this session", len(replies), map[bool]string{true: "y", false: "ies"}[len(replies) == 1]), 5*time.Second)
		return nil
	}
	text := replies[n-1].Text()
	blocks := codeBlocks(text)
	// copyFullResponse (Claude Code's "Skip the /copy picker") copies
	// the whole reply without asking.
	if len(blocks) == 0 || m.loadSettings().Bool("copyFullResponse", false) {
		return copyText(text, "Reply")
	}
	opts := []dialogs.Option{{Label: "Full response", Value: "all", Detail: kit.Plural(strings.Count(text, "\n")+1, "line")}}
	for i, b := range blocks {
		label := fmt.Sprintf("Code block %d", i+1)
		detail := kit.Plural(strings.Count(b.body, "\n")+1, "line")
		if b.lang != "" {
			detail = kit.Clean(b.lang) + " · " + detail
		}
		opts = append(opts, dialogs.Option{Label: label, Value: strconv.Itoa(i), Detail: detail})
	}
	opts = append(opts, dialogs.Option{Label: "Always copy the full response", Value: "always", Detail: "skip this picker from now on (/config)"})
	return m.Push(&kit.Menu{
		PaneID: "copy", Heading: "Copy to clipboard", Sel: dialogs.NewSelect(opts),
		Subtitle: []string{"  " + kit.Dim(m.env(), "This reply has code blocks. What should be copied?")},
		Choose: func(o dialogs.Option) tea.Cmd {
			switch o.Value {
			case "all":
				return tea.Batch(dialogs.Close("copy", ""), copyText(text, "Reply"))
			case "always":
				if err := m.saveSetting("copyFullResponse", true); err != nil {
					m.toast("copyFullResponse not saved: "+err.Error(), 5*time.Second)
				}
				return tea.Batch(dialogs.Close("copy", ""), copyText(text, "Reply"))
			}
			i, _ := strconv.Atoi(o.Value)
			return tea.Batch(dialogs.Close("copy", ""), copyText(blocks[i].body, fmt.Sprintf("Code block %d", i+1)))
		},
	})
}
