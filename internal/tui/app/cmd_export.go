package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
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
		Name: "export", ArgHint: "[filename]", Description: "Export this session to a file or clipboard",
		Gate: string(daemonlink.GateExport),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			if f := strings.TrimSpace(args); f != "" {
				return m.exportTo(f)
			}
			// The default file name is the first prompt's: the older
			// history is read first (PERF-HIST-06).
			return m.whenHistory(func(m *Model) tea.Cmd { return m.exportMenu() })
		},
	})
	commands.Register(&commands.Command{
		Name: "copy", Description: "Copy the last response to clipboard (/copy 2 for the one before)",
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			if m.s.HasOlder() && len(assistantReplies(m.s)) < copyRecent {
				// /copy reaches back 20 replies: the older ones first.
				arg := strings.TrimSpace(args)
				return m.whenHistory(func(m *Model) tea.Cmd { return m.copyReply(arg) })
			}
			return m.copyReply(strings.TrimSpace(args))
		},
	})
}

// exportFormat is the export format: Claude Code always writes the
// plain-text render, whatever the file name's extension.
func exportFormat(string) string { return "text" }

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
		Hint: "↑/↓ to navigate · enter to select · esc to cancel",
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
		// Claude Code 2.1.341: a "File name" caption over a bare "> "
		// field; Enter on an empty one says "✘ File name is required".
		InputID: "export-file", Heading: "Export conversation", Caption: "File name", Prompt: true, Field: name,
		EmptyErr: "✘ File name is required",
		Hint:     "enter to save · esc to go back",
		Submit:   func(v string) tea.Cmd { return m.exportSave(v, true) },
		Cancel:   func() tea.Cmd { return m.exportMenu() },
	})
}

// exportOverwrite asks before replacing an existing file (menu flow).
func (m *Model) exportOverwrite(name, path string) tea.Cmd {
	opts := []dialogs.Option{
		{Label: "No, change the name", Value: "no"},
		{Label: "Yes, overwrite", Value: "yes"},
	}
	back := func() tea.Cmd { return tea.Batch(dialogs.Close("export-overwrite", ""), m.exportFileInput(name)) }
	// Claude Code 2.1.341: a bold warning-coloured title, no numbers,
	// "enter to confirm".
	sel := dialogs.NewSelect(opts)
	sel.HideIndexes = true
	return m.Push(&kit.Menu{
		PaneID: "export-overwrite", Heading: "Overwrite this file?", HeadingTok: theme.Warning,
		Subtitle: []string{"  A file with this name is already there.", "  " + kit.Dim(m.env(), path)},
		Sel:      sel,
		Hint:     "enter to confirm · esc to go back",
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

func (m *Model) export(format, args string, then func(m *Model, r exportResult) tea.Cmd) tea.Cmd {
	return call(m, "session.export", map[string]any{"session_id": m.sid(), "format": format}, func(m *Model, r exportResult, err error) tea.Cmd {
		if err != nil {
			text := "Couldn't export conversation: " + errText(err)
			return m.exportReport(args, text, toastFallback(text, 6*time.Second))
		}
		if text, ok := m.exportRendered(); ok {
			r.Content = text
		}
		return then(m, r)
	})
}

// exportWidth is the width Claude Code 2.1.358 draws an export at,
// whatever the terminal's (live at 120 columns: the prompt rows of the
// file are 80 wide).
const exportWidth = 80

// exportRendered is the conversation as Claude Code 2.1.358 exports it
// (live, the file of `/export` in a side-by-side run): the rows of the
// conversation view, header first (`❯ prompt`, `● answer`, `✻ Brewed
// for 2s · done 10:14 AM`, a local command as `❯ /rename` with its
// `⎿` output), not a list of `> prompt` paragraphs. ok is false when
// this client does not hold the whole conversation (older pages not
// loaded, or nothing loaded): the daemon's text is written then.
func (m *Model) exportRendered() (string, bool) {
	if m.s == nil || len(m.s.Items()) == 0 || m.s.HasOlder() {
		return "", false
	}
	o := m.trOptions()
	o.Detailed, o.Focus, o.Motion = false, false, 0
	return m.tr.PlainText(m.s, exportWidth, o), true
}

// exportClipboard copies the conversation and records the outcome in
// Claude Code's words ("Conversation <how><hint>").
func (m *Model) exportClipboard() tea.Cmd {
	return m.export("text", "", func(m *Model, r exportResult) tea.Cmd {
		return m.clipboard(r.Content, nil, func(m *Model, how term.CopyMethod, _ any) tea.Cmd {
			text := exportClipboardText(how)
			return m.exportReport("", text, toastFallback(text, 4*time.Second))
		})
	})
}

// exportClipboardText is Claude Code's "Conversation <how><hint>".
func exportClipboardText(how term.CopyMethod) string {
	switch how {
	case term.CopyTmux:
		return "Conversation copied to tmux buffer · paste with prefix + ]"
	case term.CopyOSC52:
		return "Conversation sent to your terminal's clipboard · if paste fails, /export to a file"
	case copyNone:
		return "Conversation not copied to clipboard · /export to a file instead"
	}
	return "Conversation copied to clipboard"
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
	return m.export(exportFormat(path), args, func(m *Model, r exportResult) tea.Cmd {
		content := r.Content
		return func() tea.Msg {
			err := writeExport(path, content, overwrite)
			return later(func(m *Model) tea.Cmd {
				text := "Conversation exported to " + path
				if err != nil {
					text = "Couldn't export conversation: " + nodeFSError(err)
				}
				return m.exportReport(args, text, noticeFallback(text))
			})
		}
	})
}

func writeExport(path, content string, overwrite bool) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		// Node names the directory asked for, not the parent that
		// refused.
		var pe *os.PathError
		if errors.As(err, &pe) {
			return &os.PathError{Op: "mkdir", Path: filepath.Dir(path), Err: pe.Err}
		}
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

// copyRecent is how many replies /copy reaches back (Claude Code's 20).
const copyRecent = 20

// assistantReplies lists the latest assistant messages with text, newest
// first (at most copyRecent).
func assistantReplies(s *state.Session) []*state.Item {
	var out []*state.Item
	items := s.Items()
	for i := len(items) - 1; i >= 0 && len(out) < copyRecent; i-- {
		if items[i].Type == state.ItemAssistant && strings.TrimSpace(items[i].Text()) != "" {
			out = append(out, items[i])
		}
	}
	return out
}

// copyNone: nothing reached a clipboard (Claude Code's "none": no native
// tool and a terminal that would print OSC 52 instead of taking it).
const copyNone term.CopyMethod = "none"

// copyHow is Claude Code's iHo, capitalised for /copy.
var copyHow = map[term.CopyMethod]string{
	term.CopyNativeTool: "copied to clipboard",
	term.CopyTmux:       "copied to tmux buffer",
	term.CopyOSC52:      "sent to your terminal's clipboard",
	copyNone:            "not copied to clipboard",
}

// copyWhere introduces the file /copy wrote (Claude Code's qe).
var copyWhere = map[term.CopyMethod]string{
	term.CopyNativeTool: "Also written to",
	term.CopyTmux:       "Paste with prefix + ], or use",
	term.CopyOSC52:      "If paste fails, use",
	copyNone:            "Written to",
}

// osc52Suppressed reports a terminal that prints OSC 52 instead of
// taking it (VTE before 0.53), where Claude Code sends none.
func osc52Suppressed(env term.Env) bool {
	if env == nil {
		return false
	}
	v, ok := env("VTE_VERSION")
	if !ok {
		return false
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	return err != nil || n < 5300
}

// osc52Mojibake is Claude Code's warning for VS Code 1.123 and 1.124,
// whose OSC 52 paste garbles non-ASCII text ("" when it does not apply).
func osc52Mojibake(env term.Env, text string) string {
	if env == nil {
		return ""
	}
	if p, _ := env("TERM_PROGRAM"); p != "vscode" {
		return ""
	}
	v, _ := env("TERM_PROGRAM_VERSION")
	var a, b, c int
	if n, _ := fmt.Sscanf(v, "%d.%d.%d", &a, &b, &c); n < 2 {
		return ""
	}
	if ver := a*1_000_000 + b*1_000 + c; ver < 1_123_000 || ver >= 1_125_000 {
		return ""
	}
	for _, r := range text {
		if r > 0x7f {
			return "VS Code 1.123/1.124 will mojibake this paste — update to ≥1.125"
		}
	}
	return ""
}

// clipboard puts text on the clipboard as Claude Code does: OSC 52
// through the terminal (unless it cannot take it) and a native tool off
// the Update loop; work then runs off the loop too, and done reports
// how the text went.
func (m *Model) clipboard(text string, work func() any, done func(m *Model, how term.CopyMethod, res any) tea.Cmd) tea.Cmd {
	suppressed := osc52Suppressed(m.o.Term.Env)
	var set tea.Cmd
	if !suppressed {
		set = tea.SetClipboard(text)
	}
	return tea.Batch(set, func() tea.Msg {
		how, err := nativeCopyMethod(text)
		if err != nil {
			how = term.CopyOSC52
			if suppressed {
				how = copyNone
			}
		}
		var res any
		if work != nil {
			res = work()
		}
		return later(func(m *Model) tea.Cmd { return done(m, how, res) })
	})
}

// copyDir is where /copy writes its files (Claude Code's per-user temp
// directory, <tmp>/claude-<uid>).
func copyDir() string { return filepath.Join(os.TempDir(), fmt.Sprintf("sxh-%d", os.Getuid())) }

// writeCopyFile writes text to name in copyDir.
func writeCopyFile(text, name string) (string, error) {
	dir := copyDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	if fi, err := os.Lstat(path); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		if err := os.Remove(path); err != nil {
			return "", err
		}
	}
	return path, os.WriteFile(path, []byte(text), 0o600)
}

// jsLen is the length of s as JavaScript counts it (UTF-16 units).
func jsLen(s string) int { return len(utf16.Encode([]rune(s))) }

// copyExt is Claude Code's file extension for a code block's language.
func copyExt(lang string) string {
	c := regexp.MustCompile(`[^a-zA-Z0-9]`).ReplaceAllString(lang, "")
	if c != "" && c != "plaintext" {
		return "." + c
	}
	return ".txt"
}

// copyOut copies text, writes it to file name and records the outcome
// under "/copy args" (Claude Code's C): `Copied to clipboard (N
// characters, L lines)`, then where the file is; tail ends the record.
func (m *Model) copyOut(args, text, name, tail string) tea.Cmd {
	warn := osc52Mojibake(m.o.Term.Env, text)
	type wrote struct {
		path string
		err  error
	}
	return m.clipboard(text, func() any {
		p, err := writeCopyFile(text, name)
		return wrote{p, err}
	}, func(m *Model, how term.CopyMethod, res any) tea.Cmd {
		n, l := jsLen(text), strings.Count(text, "\n")+1
		h := copyHow[how]
		head := strings.ToUpper(h[:1]) + h[1:] + " (" + kit.Plural(n, "character") + ", " + kit.Plural(l, "line") + ")"
		out := head
		if w := res.(wrote); w.err == nil {
			if warn != "" {
				out += "\n⚠ " + warn + "; the file below is unaffected"
			}
			out += "\n" + copyWhere[how] + " " + w.path
		} else if warn != "" {
			out += "\n⚠ " + warn
		}
		out += tail
		return m.record("copy", args, out, recUser, toastFallback(head, 4*time.Second))
	})
}

// copyRecord keeps a /copy outcome that copied nothing.
func (m *Model) copyRecord(args, text string, o recOpts) tea.Cmd {
	return m.record("copy", args, text, o, toastFallback(text, 4*time.Second))
}

// copyReply is /copy [N], as Claude Code 2.1.337: the Nth-latest reply
// (tables re-drawn) is copied and written to response.md; with code
// blocks or quotes a picker asks which part.
func (m *Model) copyReply(arg string) tea.Cmd {
	replies := assistantReplies(m.s)
	if len(replies) == 0 {
		return m.copyRecord(arg, "No assistant message to copy", recUser)
	}
	n := 1
	if arg != "" {
		v, err := strconv.ParseFloat(arg, 64)
		if err != nil || v != float64(int(v)) || v < 1 {
			return m.copyRecord(arg, "Usage: /copy [N] where N is 1 (latest), 2, 3, … Got: "+arg, recUser)
		}
		if int(v) > len(replies) {
			noun := "messages"
			if len(replies) == 1 {
				noun = "message"
			}
			return m.copyRecord(arg, fmt.Sprintf("Only %d assistant %s available to copy", len(replies), noun), recUser)
		}
		n = int(v)
	}
	text := normalizeTables(replies[n-1].Text())
	blocks := copyBlocksOf(text)
	if len(blocks) == 0 || m.prefs.Bool(prefs.CopyFullResponse, false) {
		return m.copyOut(arg, text, "response.md", "")
	}
	return m.copyPicker(arg, text, blocks)
}

// copyLabel is a block's row: its first non-blank line, cut at 120
// columns with "…" ("(code block)" when it has none).
func copyLabel(text string) string {
	for _, ln := range strings.Split(text, "\n") {
		if strings.TrimSpace(ln) == "" {
			continue
		}
		if ansi.StringWidth(ln) > 120 {
			return ansi.Truncate(ln, 120, "") + "…"
		}
		return ln
	}
	return "(code block)"
}

// copyPicker is Claude Code's "Copy response" picker.
func (m *Model) copyPicker(args, text string, blocks []copyBlock) tea.Cmd {
	lines := strings.Count(text, "\n") + 1
	opts := []dialogs.Option{{Label: "Full response", Value: "full", Detail: fmt.Sprintf("%d chars", jsLen(text)) + " · " + kit.Plural(lines, "line")}}
	for i, b := range blocks {
		var meta []string
		if b.quote {
			meta = append(meta, "quote")
		} else if b.lang != "" {
			meta = append(meta, kit.Clean(b.lang))
		}
		if l := strings.Count(b.text, "\n") + 1; l > 1 {
			meta = append(meta, kit.Plural(l, "line"))
		}
		opts = append(opts, dialogs.Option{Label: kit.Clean(copyLabel(b.text)), Value: strconv.Itoa(i), Detail: strings.Join(meta, " · ")})
	}
	opts = append(opts, dialogs.Option{Label: "Always copy full response", Value: "always", Detail: "Skip this picker in the future (revert via /config)"})
	// pick is the text and file name of a row.
	pick := func(v string) (string, string) {
		if v == "full" || v == "always" {
			return text, "response.md"
		}
		i, _ := strconv.Atoi(v)
		b := blocks[i]
		if b.quote {
			return b.text, "copy.md"
		}
		return b.text, "copy" + copyExt(b.lang)
	}
	sel := dialogs.NewSelect(opts)
	sel.HideIndexes, sel.DetailColumn = true, true
	return m.Push(&kit.Menu{
		PaneID: "copy", Heading: "Copy response", Sel: sel,
		Hint: "enter to copy · w to write to file · esc to cancel",
		Choose: func(o dialogs.Option) tea.Cmd {
			t, name := pick(o.Value)
			if o.Value == "always" {
				return tea.Batch(dialogs.Close("copy", ""), m.setPref(prefs.CopyFullResponse, true),
					m.copyOut(args, t, name, "\n/copy now skips this picker. Change it in /config"))
			}
			return tea.Batch(dialogs.Close("copy", ""), m.copyOut(args, t, name, ""))
		},
		Keys: func(k tea.KeyPressMsg) (bool, tea.Cmd) {
			if k.String() != "w" {
				return false, nil
			}
			o, _ := sel.Current()
			t, name := pick(o.Value)
			return true, tea.Batch(dialogs.Close("copy", ""), func() tea.Msg {
				path, err := writeCopyFile(t, name)
				return later(func(m *Model) tea.Cmd {
					if err != nil {
						return m.copyRecord(args, "Couldn't write the file: "+err.Error(), recUser)
					}
					return m.copyRecord(args, "Written to "+path, recUser)
				})
			})
		},
		Cancel: func() tea.Cmd {
			return tea.Batch(dialogs.Close("copy", ""), m.copyRecord(args, "Copy cancelled", recSystem))
		},
	})
}

// nodeFSError words a file error as Node does, which is what Claude
// Code shows: "EACCES: permission denied, mkdir '/nonexistent/dir'"
// (2.1.358, live, OWN-122: /export /nonexistent/dir/x.txt). Other
// errors keep their own text.
func nodeFSError(err error) string {
	var pe *os.PathError
	var errno syscall.Errno
	if !errors.As(err, &pe) || !errors.As(pe.Err, &errno) {
		return err.Error()
	}
	names := map[syscall.Errno][2]string{
		syscall.EACCES:  {"EACCES", "permission denied"},
		syscall.ENOENT:  {"ENOENT", "no such file or directory"},
		syscall.EEXIST:  {"EEXIST", "file already exists"},
		syscall.EISDIR:  {"EISDIR", "illegal operation on a directory"},
		syscall.ENOTDIR: {"ENOTDIR", "not a directory"},
		syscall.EROFS:   {"EROFS", "read-only file system"},
		syscall.ENOSPC:  {"ENOSPC", "no space left on device"},
		syscall.EPERM:   {"EPERM", "operation not permitted"},
	}
	n, ok := names[errno]
	if !ok {
		return err.Error()
	}
	op := pe.Op
	if op == "openat" {
		op = "open"
	}
	return n[0] + ": " + n[1] + ", " + op + " '" + pe.Path + "'"
}
