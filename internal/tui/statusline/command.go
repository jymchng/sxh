package statusline

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The custom status line (requirements CFG-07, CFG-08): the settings'
//
//	"statusLine": {"type": "command", "command": "~/.config/sxh/statusline.sh",
//	               "padding": 0, "refreshInterval": 0}
//
// names a shell command. The app runs it (RunCommand) with the session as
// JSON on stdin (Input) whenever the session changes, and stores the
// first line of its output in the session mirror under ExtCommand. The
// footer then shows that line in place of its built-in right side
// (model · ctx N%). ExtHideRight hides the built-in right side without a
// command (the "footer status" setting).

// RightOverride replaces the footer's right side: ok=false leaves the
// registered Right segments in place; ok=true shows text (already styled;
// "" shows nothing). Toasts still take precedence.
type RightOverride func(c Ctx) (text string, ok bool)

var (
	overrideMu sync.RWMutex
	overrides  []RightOverride
)

// RegisterRightOverride adds an override (call from init()). The first one
// that reports ok wins.
func RegisterRightOverride(o RightOverride) {
	overrideMu.Lock()
	defer overrideMu.Unlock()
	overrides = append(overrides, o)
}

func rightOverride(c Ctx) (string, bool) {
	overrideMu.RLock()
	defer overrideMu.RUnlock()
	for _, o := range overrides {
		if t, ok := o(c); ok {
			return t, true
		}
	}
	return "", false
}

// Session extension keys.
const (
	// ExtCommand holds *CommandState: the last result of the status line
	// command.
	ExtCommand = "statusline.command"
	// ExtHideRight (bool) hides the built-in right side of the footer.
	ExtHideRight = "statusline.hide_right"
)

// CommandState is the last outcome of the status line command.
type CommandState struct {
	Text    string // first output line, sanitised (SGR colours kept)
	Err     string // why the last run failed ("" = it worked)
	Padding int    // extra columns right of the text
}

func init() {
	RegisterRightOverride(func(c Ctx) (string, bool) {
		if c.S == nil {
			return "", false
		}
		if st, ok := c.S.Ext(ExtCommand).(*CommandState); ok && st != nil {
			pad := strings.Repeat(" ", min(max(st.Padding, 0), 20))
			if st.Err != "" {
				// The full error is in /statusline and /doctor.
				msg := term.Truncate("statusline: "+term.Sanitize(st.Err, term.Inline), maxErrCells)
				return c.Theme.Render(theme.Subtle, msg) + pad, true
			}
			if st.Text == "" {
				return "", true
			}
			if strings.Contains(st.Text, "\x1b") {
				return st.Text + pad, true
			}
			return c.Theme.Render(theme.Subtle, st.Text) + pad, true
		}
		if hide, _ := c.S.Ext(ExtHideRight).(bool); hide {
			return "", true
		}
		return "", false
	})
}

// CommandConfig is the statusLine setting's object.
type CommandConfig struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	// Padding is the number of extra columns right of the output.
	Padding int `json:"padding,omitempty"`
	// RefreshInterval re-runs the command every N seconds (0 = only when
	// the session changes). As in Claude Code 2.1.339 (refreshInterval:
	// number().min(1).optional().catch(undefined)) a value under 1 or
	// not a number is dropped, not an error.
	RefreshInterval float64 `json:"refreshInterval,omitempty"`
	// HideVimModeIndicator hides the composer's `-- INSERT --` /
	// `-- VISUAL --` label (a script that renders vim.mode itself).
	HideVimModeIndicator bool `json:"hideVimModeIndicator,omitempty"`
}

// Refresh is the re-run period (0: none).
func (c CommandConfig) Refresh() time.Duration {
	if c.RefreshInterval < 1 {
		return 0
	}
	return time.Duration(c.RefreshInterval * float64(time.Second))
}

// ParseCommandConfig decodes and validates a statusLine value. A nil or
// JSON null value is "not configured": the zero config and no error.
func ParseCommandConfig(raw json.RawMessage) (CommandConfig, error) {
	var c CommandConfig
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		return c, nil
	}
	// refreshInterval is read on its own: a bad value is dropped.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return CommandConfig{}, fmt.Errorf("statusLine: %w", err)
	}
	ri := fields["refreshInterval"]
	delete(fields, "refreshInterval")
	rest, _ := json.Marshal(fields)
	if err := json.Unmarshal(rest, &c); err != nil {
		return CommandConfig{}, fmt.Errorf("statusLine: %w", err)
	}
	if len(ri) > 0 {
		var v float64
		if json.Unmarshal(ri, &v) == nil && v >= 1 {
			c.RefreshInterval = v
		}
	}
	if c.Type == "" {
		c.Type = "command"
	}
	switch {
	case c.Type != "command":
		return CommandConfig{}, fmt.Errorf("statusLine.type: %q is not supported (use \"command\")", c.Type)
	case strings.TrimSpace(c.Command) == "":
		return CommandConfig{}, errors.New("statusLine.command: empty")
	case c.Padding < 0:
		return CommandConfig{}, errors.New("statusLine.padding: must be 0 or more")
	}
	return c, nil
}

// Enabled reports a usable command.
func (c CommandConfig) Enabled() bool {
	return c.Type == "command" && strings.TrimSpace(c.Command) != ""
}

// Input is the JSON document the command reads on stdin. It carries real
// values only: anything the TUI does not know is omitted.
type Input struct {
	SessionID   string `json:"session_id"`
	SessionName string `json:"session_name,omitempty"`
	// TranscriptPath is the session's transcript file (storage.status).
	TranscriptPath string `json:"transcript_path,omitempty"`
	Cwd            string `json:"cwd,omitempty"`
	// PromptID identifies the prompt being answered (the last turn).
	PromptID      string          `json:"prompt_id,omitempty"`
	Model         *InputModel     `json:"model,omitempty"`
	Effort        *InputEffort    `json:"effort,omitempty"`
	Workspace     *InputWorkspace `json:"workspace,omitempty"`
	Version       string          `json:"version,omitempty"`
	Cost          *InputCost      `json:"cost,omitempty"`
	ContextWindow *InputContext   `json:"context_window,omitempty"`
	// OutputStyle, Exceeds200k, FastMode and Thinking are always sent,
	// as Claude Code 2.1.339 sends them: {"output_style":{"name":
	// "default"},"exceeds_200k_tokens":false,"fast_mode":false,
	// "thinking":{"enabled":true}}.
	OutputStyle InputOutputStyle `json:"output_style"`
	Exceeds200k bool             `json:"exceeds_200k_tokens"`
	FastMode    bool             `json:"fast_mode"`
	Thinking    InputThinking    `json:"thinking"`
	// RateLimits are the provider's windows by name (five_hour,
	// seven_day, … or requests, tokens, …), each only while it has not
	// reset (SESS-26).
	RateLimits map[string]InputRateLimit `json:"rate_limits,omitempty"`
	// PromptCache is Claude Code's prompt_cache object (SESS-20),
	// present after the first response.
	PromptCache *InputPromptCache `json:"prompt_cache,omitempty"`
	// Vim is the composer's vim mode, present in vim mode only.
	Vim      *InputVim      `json:"vim,omitempty"`
	Agent    *InputAgent    `json:"agent,omitempty"`
	PR       *InputPR       `json:"pr,omitempty"`
	Worktree *InputWorktree `json:"worktree,omitempty"`
	Sxh      *InputSxh      `json:"sxh,omitempty"`
}

// InputRateLimit is one rate-limit window.
type InputRateLimit struct {
	UsedPercentage float64 `json:"used_percentage"`
	ResetsAt       *int64  `json:"resets_at,omitempty"`
}

// InputPromptCache is Claude Code 2.1.337's status line prompt_cache
// object (Unix seconds).
type InputPromptCache struct {
	Warm                bool             `json:"warm"`
	CachingObserved     bool             `json:"caching_observed"`
	TTL                 string           `json:"ttl"`
	ExpiresAt           *int64           `json:"expires_at"`
	Requests            int64            `json:"requests"`
	Misses              int64            `json:"misses"`
	ExpectedRebuilds    int64            `json:"expected_rebuilds"`
	HitRatio            *float64         `json:"hit_ratio"`
	CacheWriteTokens    int64            `json:"cache_write_tokens"`
	MissRecacheTokens   int64            `json:"miss_recache_tokens"`
	LastMissAt          *int64           `json:"last_miss_at"`
	LastMissCause       *InputMissCause  `json:"last_miss_cause"`
	MissCauses          map[string]int64 `json:"miss_causes"`
	RecacheTokensIfCold *int64           `json:"recache_tokens_if_cold"`
}

// InputMissCause is the likely cause of the last miss.
type InputMissCause struct {
	Causes          []string `json:"causes"`
	ToolsAdded      *int64   `json:"tools_added,omitempty"`
	ToolsRemoved    *int64   `json:"tools_removed,omitempty"`
	SystemCharDelta *int64   `json:"system_char_delta,omitempty"`
}

// InputModel names the session's model.
type InputModel struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name,omitempty"`
	Provider    string `json:"provider,omitempty"`
}

// InputEffort is the session's configured effort.
type InputEffort struct {
	Level string `json:"level"`
}

// InputWorkspace holds the session's directory and the directory sxh
// was started for.
type InputWorkspace struct {
	CurrentDir string `json:"current_dir,omitempty"`
	ProjectDir string `json:"project_dir,omitempty"`
	// AddedDirs are the directories added with /add-dir or --add-dir
	// (an empty list when there is none).
	AddedDirs []string `json:"added_dirs"`
	// GitWorktree is the linked git worktree's name when the directory
	// is in one; Repo the origin remote's identity.
	GitWorktree string     `json:"git_worktree,omitempty"`
	Repo        *InputRepo `json:"repo,omitempty"`
}

// InputRepo is the repository named by the origin remote.
type InputRepo struct {
	Host  string `json:"host"`
	Owner string `json:"owner"`
	Name  string `json:"name"`
}

// InputAgent names the main agent (--agent, the agent setting).
type InputAgent struct {
	Name string `json:"name"`
}

// InputPR is the open pull request of the branch (the footer badge).
type InputPR struct {
	Number      int    `json:"number"`
	URL         string `json:"url"`
	ReviewState string `json:"review_state,omitempty"`
}

// InputWorktree is the worktree of a -w session.
type InputWorktree struct {
	Name           string `json:"name"`
	Path           string `json:"path"`
	Branch         string `json:"branch,omitempty"`
	OriginalCwd    string `json:"original_cwd"`
	OriginalBranch string `json:"original_branch,omitempty"`
}

// InputOutputStyle names the session's output style ("default" when
// none is set).
type InputOutputStyle struct {
	Name string `json:"name"`
}

// InputThinking says whether extended thinking is on for the session.
type InputThinking struct {
	Enabled bool `json:"enabled"`
}

// InputVim is Claude Code's vim object: {"mode":"INSERT"|"NORMAL"|
// "VISUAL"|"VISUAL LINE"}.
type InputVim struct {
	Mode string `json:"mode"`
}

// InputCost is the session's cost so far, from the daemon's usage totals.
type InputCost struct {
	TotalCostUSD *float64 `json:"total_cost_usd,omitempty"`
	// TotalDurationMS is the session's wall time; the lines are those
	// the session's edits added and removed (session.usage).
	TotalDurationMS    int64 `json:"total_duration_ms"`
	TotalAPIDurationMS int64 `json:"total_api_duration_ms"`
	TotalLinesAdded    int64 `json:"total_lines_added"`
	TotalLinesRemoved  int64 `json:"total_lines_removed"`
}

// InputContext is the context window fill, from the last model call.
type InputContext struct {
	TotalInputTokens  int64 `json:"total_input_tokens"`
	TotalOutputTokens int64 `json:"total_output_tokens"`
	ContextWindowSize int64 `json:"context_window_size,omitempty"`
	// CurrentUsage is the last model call's usage, as Claude Code
	// 2.1.339 sends it.
	CurrentUsage        *InputCurrentUsage `json:"current_usage,omitempty"`
	UsedPercentage      *int64             `json:"used_percentage,omitempty"`
	RemainingPercentage *int64             `json:"remaining_percentage,omitempty"`
}

// InputCurrentUsage is the last model call's token usage.
type InputCurrentUsage struct {
	InputTokens              int64 `json:"input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
}

// InputSxh carries sxh-specific facts.
type InputSxh struct {
	SessionState     string `json:"session_state,omitempty"`
	PermissionMode   string `json:"permission_mode,omitempty"`
	PendingApprovals int    `json:"pending_approvals"`
	Connection       string `json:"connection,omitempty"`
	DaemonVersion    string `json:"daemon_version,omitempty"`
}

// DefaultTimeout bounds one run of the command.
const DefaultTimeout = 5 * time.Second

// Debounce is the quiet period after a session change before the command
// runs (CFG-07).
const Debounce = 300 * time.Millisecond

// ErrCancelled is RunCommand's error when its context was cancelled: a
// newer update replaced the run, and its output is not shown.
var ErrCancelled = errors.New("status line run cancelled")

// maxOutput caps what is read from the command.
const maxOutput = 16 << 10

// RunCommand runs command through `sh -c` with input on stdin and returns
// the first non-empty line of its stdout, sanitised. It blocks until the
// command ends or timeout passes: call it off the Update loop.
func RunCommand(ctx context.Context, command string, input []byte, timeout time.Duration) (string, error) {
	return RunCommandEnv(ctx, command, input, timeout, nil)
}

// RunCommandEnv is RunCommand with env (KEY=VALUE) added to the
// terminal's environment: the session's variables Claude Code sets for
// its statusLine command (session.child_env).
func RunCommandEnv(ctx context.Context, command string, input []byte, timeout time.Duration, env []string) (string, error) {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Stdin = bytes.NewReader(input)
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	var stdout, stderr capped
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	// A grandchild keeping the pipes open must not hold the run past the
	// timeout.
	cmd.WaitDelay = 200 * time.Millisecond
	err := cmd.Run()
	if parent.Err() != nil {
		// A newer update cancelled this run (CFG-07).
		return "", ErrCancelled
	}
	if ctx.Err() == context.DeadlineExceeded {
		return "", fmt.Errorf("timed out after %s", timeout)
	}
	if err != nil {
		msg := err.Error()
		if l := firstLine(stderr.String()); l != "" {
			msg += ": " + term.Sanitize(l, term.Inline)
		}
		return "", errors.New(msg)
	}
	return SanitizeOutput(firstLine(stdout.String())), nil
}

func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(strings.TrimRight(l, "\r")); l != "" {
			return l
		}
	}
	return ""
}

// capped is a writer that keeps the first maxOutput bytes.
type capped struct{ b bytes.Buffer }

func (c *capped) Write(p []byte) (int, error) {
	if room := maxOutput - c.b.Len(); room > 0 {
		c.b.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func (c *capped) String() string { return c.b.String() }

// maxCells caps the width of the output; maxErrCells that of an error.
const (
	maxCells    = 120
	maxErrCells = 48
)

// SanitizeOutput makes one line of command output safe to draw: SGR
// colour sequences (ESC [ … m) are kept, every other escape sequence and
// control character is removed (term.Sanitize), and a reset is appended
// when any colour was set.
func SanitizeOutput(line string) string {
	var b strings.Builder
	styled := false
	width := 0
	flush := func(text string) {
		if text == "" || width >= maxCells {
			return
		}
		text = term.Sanitize(text, term.Inline)
		if w := term.Width(text); width+w > maxCells {
			text = term.Truncate(text, maxCells-width)
		}
		width += term.Width(text)
		b.WriteString(text)
	}
	rest := line
	for {
		i := strings.Index(rest, "\x1b[")
		if i < 0 {
			flush(rest)
			break
		}
		// A CSI sequence: parameter and intermediate bytes, then one
		// final byte. Only plain SGR (digits, ';', ':' then 'm') is kept.
		j, sgr := i+2, true
		for j < len(rest) && rest[j] >= 0x20 && rest[j] <= 0x3f {
			if !(rest[j] >= '0' && rest[j] <= '9' || rest[j] == ';' || rest[j] == ':') {
				sgr = false
			}
			j++
		}
		flush(rest[:i])
		if j < len(rest) && rest[j] == 'm' && sgr {
			b.WriteString(rest[i : j+1])
			styled = true
		}
		rest = rest[min(j+1, len(rest)):]
	}
	if styled {
		b.WriteString("\x1b[m")
	}
	return b.String()
}
