package application

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/sxh-io/sxh/internal/settings"
)

// The output of a user "!" command as Claude Code 2.1.336 hands it to
// the model (docs/cc-parity/midturn-queue.md §6, processBashCommand and
// the tool-result persistence it calls):
//
//   - a command that succeeded with more than bashOutputMaxChars
//     characters of output has it saved to a file; the model gets a
//     <persisted-output> block with the path and a 2 KB preview;
//   - a command that failed has only the first bashOutputMaxChars
//     characters of its output sent, with no note;
//   - a command moved to the background (Ctrl+B, or still running at its
//     timeout) is reported as such, no model turn answers it, and the
//     process manager's exit notice tells the model when it ends.
//
// Sizes are counted as Claude Code counts them: in UTF-16 code units
// (JavaScript string length).

const (
	// bashOutputMaxChars is Claude Code's default bashOutputMaxChars: the
	// output a successful command may send inline, and the part of a
	// failed command's output that is sent.
	bashOutputMaxChars = 30000
	// persistPreviewChars is the preview of a saved output (Claude Code
	// Dj: "Preview (first 2KB)").
	persistPreviewChars = 2000
	// persistCapBytes bounds a saved output file (Claude Code Rmr, 1 GiB).
	persistCapBytes = 1 << 30
)

// Claude Code's markers (RJ, GBe, the iqe caveat wrapper wge).
const (
	persistedOpen  = "<persisted-output>"
	persistedClose = "</persisted-output>"
	// localCommandCaveat precedes a "!" command that no model turn
	// answers (Claude Code iqe: respondToBashCommands off, or the command
	// moved to the background).
	localCommandCaveat = "<local-command-caveat>The command below was run directly in sxh, not sent to you as a request, and its output goes straight to the user. It's recorded here as context for later messages.</local-command-caveat>"
	// persistEscapeNote follows a preview whose angle brackets were
	// escaped (Claude Code L).
	persistEscapeNote = "The backslash after each opening angle bracket and before each closing one in this preview was added by sxh; it is not in the output or the saved file.\n"
)

// Background reasons of a user command (shellContent.Background).
const (
	shellBgUser    = "user"    // Ctrl+B (session.shell_background)
	shellBgTimeout = "timeout" // still running at its timeout
)

// utf16Len is the JavaScript length of s.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// utf16Prefix returns the longest prefix of s of at most n UTF-16 code
// units (a surrogate pair is never split).
func utf16Prefix(s string, n int) string {
	units := 0
	for i, r := range s {
		w := 1
		if r >= 0x10000 {
			w = 2
		}
		if units+w > n {
			return s[:i]
		}
		units += w
	}
	return s
}

// formatFileSize is Claude Code's byte formatter (bn): "1023 bytes",
// "106.3KB", "1GB".
func formatFileSize(n int64) string {
	fixed := func(v float64) string {
		return strings.TrimSuffix(strconv.FormatFloat(v, 'f', 1, 64), ".0")
	}
	round1 := func(v float64) float64 { f, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'f', 1, 64), 64); return f }
	kb := float64(n) / 1024
	if kb < 1 {
		return fmt.Sprintf("%d bytes", n)
	}
	if round1(kb) < 1024 {
		return fixed(kb) + "KB"
	}
	mb := kb / 1024
	if round1(mb) < 1024 {
		return fixed(mb) + "MB"
	}
	return fixed(mb/1024) + "GB"
}

// persistPreview is Claude Code's O4e: the first persistPreviewChars
// characters, cut at the last line end when that keeps more than half.
func persistPreview(s string) (preview string, hasMore bool) {
	if utf16Len(s) <= persistPreviewChars {
		return s, false
	}
	head := utf16Prefix(s, persistPreviewChars)
	if i := strings.LastIndexByte(head, '\n'); i >= 0 && utf16Len(head[:i]) > persistPreviewChars/2 {
		return head[:i], true
	}
	return head, true
}

// Angle brackets Claude Code escapes in a preview: ASCII and the
// lookalikes its sanitizer folds onto them (UV).
const (
	openBrackets  = "<≪⋘⪡⫷⟪︽"
	closeBrackets = ">≫⋙⪢⫸⟫︾"
)

// escapeBrackets is Claude Code's A: a backslash after each opening
// angle bracket and before each closing one, so that the output cannot
// close or open a tag around it.
func escapeBrackets(s string) string {
	if !strings.ContainsAny(s, openBrackets+closeBrackets) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case strings.ContainsRune(openBrackets, r):
			b.WriteRune(r)
			b.WriteByte('\\')
		case strings.ContainsRune(closeBrackets, r):
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// persistedOutputText is the <bash-stdout> content of a saved output:
// Claude Code's uDe/Me block as processBashCommand rewrites it, with the
// angle brackets of the inner text escaped.
func persistedOutputText(c shellContent) string {
	var inner strings.Builder
	if c.OutputCut > 0 {
		fmt.Fprintf(&inner, "Output exceeded the %s persist limit; only the first %s were saved to: %s\n",
			formatFileSize(c.OutputCut), formatFileSize(c.OutputCut), c.OutputFile)
	} else {
		fmt.Fprintf(&inner, "Output too large (%s). Full output saved to: %s\n", formatFileSize(c.OutputSize), c.OutputFile)
	}
	inner.WriteString("\nPreview (first " + formatFileSize(persistPreviewChars) + "):\n" + c.Stdout)
	if c.PreviewMore {
		inner.WriteString("\n...\n")
	}
	raw := inner.String()
	esc := escapeBrackets(raw)
	if esc != raw {
		esc += persistEscapeNote
	}
	return persistedOpen + "\n" + esc + persistedClose
}

// backgroundText is what Claude Code's Bash tool reports for a command
// moved to the background, word for word: it names Claude Code's Read
// tool, which sxh's tool registry answers to as an alias
// (builtin.RegisterClaudeCodeAliases). Claude Code 2.1.351 (W-15, live
// in -p and in a terminal) adds no TaskStop sentence.
func backgroundText(reason, processID, logPath string, timeout time.Duration, soFar string) string {
	if reason == shellBgUser {
		return "Command was manually backgrounded by user with ID: " + processID + ". Output is being written to: " + logPath + "."
	}
	msg := fmt.Sprintf("Command did not complete within its %ss timeout and was moved to the background (ID: %s). Output is being written to: %s. You will be notified when it completes. It is running now: do not start a second copy while it runs.",
		strconv.FormatFloat(timeout.Seconds(), 'f', -1, 64), processID, logPath)
	if strings.TrimSpace(soFar) == "" {
		msg += " No output had been read from it when it was moved. A program that buffers its output, or a pipe into one such as tail, can keep the output file empty until the command finishes."
	}
	msg += " To check interim output, use Read on that file path."
	if s := strings.TrimRight(soFar, "\n"); strings.TrimSpace(s) != "" {
		return s + "\n" + msg
	}
	return msg
}

// outputSpill saves a command's whole output to a file once it may be
// too large to send inline, and counts it as Claude Code does.
type outputSpill struct {
	// max is the session's bashOutputMaxChars (0: the default).
	max  int
	path string

	mu         sync.Mutex
	f          *os.File
	err        error
	head       []byte // output before the file was opened
	written    int64  // bytes in the file
	total      int64  // bytes seen
	units      int64  // UTF-16 code units seen
	trailingNL int64  // newlines at the end of the output so far
	pending    []byte // an incomplete UTF-8 sequence at a chunk end
}

func newOutputSpill(path string, maxChars int) *outputSpill {
	return &outputSpill{path: path, max: maxChars}
}

// Claude Code clamps bashOutputMaxChars to 4000-128000.
const (
	bashOutputMinSetting = 4000
	bashOutputMaxSetting = 128000
)

// bashOutputLimit is the session's bashOutputMaxChars setting, clamped
// as Claude Code clamps it; 0 when no settings source sets it.
func (s *Services) bashOutputLimit(sessionID string) int {
	snap, err := s.SettingsForSession(context.Background(), sessionID)
	if err != nil {
		return 0
	}
	n, ok := snap.Int(settings.KeyBashOutputMax)
	if !ok || n <= 0 {
		// BASH_MAX_OUTPUT_LENGTH applies when the setting is not set
		// (Claude Code: the setting replaces the variable).
		if n, ok := EnvInt(s.SessionEnvLookup(context.Background(), sessionID), envBashMaxOutput, 1, bashMaxOutputCap); ok {
			return n
		}
		return 0
	}
	return min(max(n, bashOutputMinSetting), bashOutputMaxSetting)
}

// outputChars is a bashOutputMaxChars value, or the default when 0.
func outputChars(n int) int {
	if n > 0 {
		return n
	}
	return bashOutputMaxChars
}

func (o *outputSpill) write(p []byte) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.total += int64(len(p))
	o.count(p)
	if n := len(p) - len(strings.TrimRight(string(p), "\n")); n == len(p) {
		o.trailingNL += int64(n)
	} else {
		o.trailingNL = int64(n)
	}
	if o.err != nil {
		return
	}
	if o.f == nil {
		o.head = append(o.head, p...)
		// A string of more than bashOutputMaxChars UTF-16 units has more
		// bytes than that too: below it the output stays inline.
		if len(o.head) <= outputChars(o.max) {
			return
		}
		if err := os.MkdirAll(filepath.Dir(o.path), 0o700); err != nil {
			o.err = err
			return
		}
		f, err := os.OpenFile(o.path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			o.err = err
			return
		}
		o.f, p, o.head = f, o.head, nil
	}
	if room := int64(persistCapBytes) - o.written; int64(len(p)) > room {
		p = p[:max(room, 0)]
	}
	if len(p) == 0 {
		return
	}
	n, err := o.f.Write(p)
	o.written += int64(n)
	if err != nil {
		o.err = err
	}
}

// count adds the UTF-16 length of p, carrying a split UTF-8 sequence.
func (o *outputSpill) count(p []byte) {
	if len(o.pending) > 0 {
		p = append(append([]byte(nil), o.pending...), p...)
		o.pending = nil
	}
	for len(p) > 0 {
		r, size := utf8.DecodeRune(p)
		if r == utf8.RuneError && size <= 1 && !utf8.FullRune(p) {
			o.pending = append([]byte(nil), p...)
			return
		}
		if r >= 0x10000 {
			o.units += 2
		} else {
			o.units++
		}
		p = p[size:]
	}
}

// saved closes the file and reports whether it holds the output (whole,
// or up to persistCapBytes: cut is then the cap).
func (o *outputSpill) saved() (path string, cut int64, ok bool) {
	if o == nil {
		return "", 0, false
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.f == nil {
		return "", 0, false
	}
	err := o.f.Close()
	o.f = nil
	if o.err != nil || err != nil {
		_ = os.Remove(o.path)
		return "", 0, false
	}
	if o.total > o.written {
		cut = o.written
	}
	return o.path, cut, true
}

// size is the UTF-16 length of the output without its trailing newlines
// (the content Claude Code measures).
func (o *outputSpill) size() int64 {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.units + int64(len(o.pending)) - o.trailingNL
}

// discard drops the file.
func (o *outputSpill) discard() {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.f != nil {
		_ = o.f.Close()
		o.f = nil
		_ = os.Remove(o.path)
	}
}

// persistShellOutput applies Claude Code's persistence to the output of
// a successful command: above bashOutputMaxChars it is saved to a file
// and the item keeps the preview. When the file cannot be written the
// output stays inline, as Claude Code leaves it when saving fails.
func (s *Services) persistShellOutput(c *shellContent, spill *outputSpill) {
	out := strings.TrimRight(c.Stdout+c.Stderr, "\n")
	size := int64(utf16Len(out))
	if spill != nil {
		size = max(size, spill.size())
	}
	if size <= int64(outputChars(c.MaxChars)) {
		spill.discard()
		return
	}
	path, cut, ok := spill.saved()
	if !ok {
		return
	}
	c.Stdout, c.PreviewMore = persistPreview(out)
	c.Stderr, c.Truncated = "", false
	c.OutputFile, c.OutputSize, c.OutputCut = path, size, cut
}
