package extmodule

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/server"
)

// Built-in prompt commands (Claude Code 2.1.337's `type: "prompt"`
// built-ins whose prompt is computed on the machine: /security-review,
// /team-onboarding, /insights). commands.builtin_prompt renders one; the
// client submits the prompt as a command turn (turn.submit {command}),
// as it does for /init. Documented in docs/protocol/extensions.md
// ("Built-in prompt commands").

// MethodCommandsBuiltinPrompt renders a built-in prompt command.
const MethodCommandsBuiltinPrompt = "commands.builtin_prompt"

// FeatureBuiltinPrompts advertises commands.builtin_prompt.
const FeatureBuiltinPrompts = "builtin_prompts"

//go:embed builtinprompts/*.md
var builtinPromptFS embed.FS

func builtinPromptText(name string) string {
	b, _ := builtinPromptFS.ReadFile("builtinprompts/" + name)
	return string(b)
}

// BuiltinPrompt is the result of commands.builtin_prompt.
type BuiltinPrompt struct {
	Name   string `json:"name"`
	Prompt string `json:"prompt"`
	// AllowedTools are the tools Claude Code's command allows without a
	// prompt (its allowedTools), for the client to show or apply.
	AllowedTools []string `json:"allowed_tools,omitempty"`
	// Effort is the command's effort level ("" = the session's).
	Effort string `json:"effort,omitempty"`
	// ShellRan lists the shell expansions that ran (security-review).
	ShellRan []dto.ShellExpansion `json:"shell_ran,omitempty"`
}

func init() {
	server.RegisterRoutes("extensions.builtin_prompts", func(s *server.Server) []server.RouteSpec {
		return []server.RouteSpec{
			{Method: MethodCommandsBuiltinPrompt, Role: attachment.Controller, Session: server.SessionParam, Concurrent: true,
				Handler: handler(s, func(ctx context.Context, m *Module, p struct {
					SessionID string `json:"session_id"`
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				}) (any, error) {
					if err := requireSession(p.SessionID); err != nil {
						return nil, err
					}
					return m.BuiltinPrompt(ctx, p.SessionID, p.Name, p.Arguments)
				})},
		}
	})
	server.RegisterFeatures(FeatureBuiltinPrompts)
}

// BuiltinPrompt implements commands.builtin_prompt.
func (m *Module) BuiltinPrompt(ctx context.Context, sessionID, name, arguments string) (BuiltinPrompt, error) {
	sess, err := m.app.SessionGet(ctx, sessionID)
	if err != nil {
		return BuiltinPrompt{}, err
	}
	cwd := sess.WorkspacePath
	switch strings.TrimPrefix(strings.TrimSpace(name), "/") {
	case "security-review":
		return m.securityReviewPrompt(ctx, sessionID, cwd)
	case "team-onboarding":
		return m.teamOnboardingPrompt(ctx, cwd, time.Now())
	case "insights":
		return m.insightsPrompt(ctx, sess, arguments)
	}
	return BuiltinPrompt{}, notFound("built-in prompt command %q", name)
}

// securityReviewTools are /security-review's allowed tools (Claude
// Code's Ugs, each as Bash and PowerShell, then Read, Glob, Grep, LS,
// Task).
var securityReviewTools = func() []string {
	var out []string
	for _, c := range []string{"git diff *", "git status *", "git log *", "git show *", "git remote show *"} {
		out = append(out, "Bash("+c+")", "PowerShell("+c+")")
	}
	return append(out, "Read", "Glob", "Grep", "LS", "Task")
}()

// securityReviewFinal is appended to the rendered prompt (Claude Code's
// zgs; its closing-tip variant is an Anthropic service).
const securityReviewFinal = "Your final reply must contain the markdown report and nothing else."

func (m *Module) securityReviewPrompt(ctx context.Context, sessionID, cwd string) (BuiltinPrompt, error) {
	out := BuiltinPrompt{Name: "security-review", AllowedTools: securityReviewTools}
	if !insideGitRepo(ctx, cwd) {
		out.Prompt = "Tell the user: /security-review needs to run inside a git repository, but the current working directory (`" + cwd + "`) is not one.\n\n" +
			"If the repository is in a subdirectory, `cd` into it first and then re-run /security-review.\n\n" +
			"If this is a self-hosted runner session created without a `git_repository` source, either add one at session creation so the runner clones it and sets the working directory, or `cd` into the cloned repo before running the review."
		return out, nil
	}
	run := m.shellRunner(ctx, sessionID, "", "", "command:security-review", &out.ShellRan)
	body, err := extensions.Render(builtinPromptText("security_review.md"), "", run)
	if err != nil {
		return BuiltinPrompt{}, renderError(ctx, err)
	}
	out.Prompt = body + securityReviewFinal
	return out, nil
}

// insideGitRepo reports whether dir is in a git work tree.
func insideGitRepo(ctx context.Context, dir string) bool {
	cmd := exec.CommandContext(ctx, "git", "rev-parse", "--is-inside-work-tree")
	cmd.Dir = dir
	b, err := cmd.Output()
	return err == nil && strings.TrimSpace(string(b)) == "true"
}

// gitOut runs git in dir and returns its trimmed output ("" on error).
func gitOut(ctx context.Context, dir string, args ...string) string {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	b, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// /team-onboarding (Claude Code 2.1.337, Bgs, KYn, _gs).

const (
	onboardingWindowDays  = 30
	onboardingMaxSessions = 60  // jYn
	onboardingFirstMsgMax = 200 // Gms
)

// onboardingTools are /team-onboarding's allowed tools (without the
// share tool, an Anthropic service).
var onboardingTools = []string{"Edit(ONBOARDING.md)", "Bash(ls *)"}

// onboardingRefused is Claude Code's Ngs.
const onboardingRefused = "\n\nIf a write to `ONBOARDING.md` is refused, tell the guide creator that it wasn't saved, in place of the \"Saved to\" line, and share nothing after it: a share would upload the older file."

type onboardingCommand struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type onboardingServer struct {
	Name      string `json:"name"`
	CallCount int    `json:"callCount"`
	URLOrigin string `json:"urlOrigin,omitempty"`
}

type onboardingSession struct {
	PRNumbers    []int  `json:"prNumbers"`
	Title        string `json:"title,omitempty"`
	FirstMessage string `json:"firstMessage,omitempty"`
}

type onboardingUsage struct {
	GeneratedBy        string              `json:"generatedBy,omitempty"`
	CurrentRepo        string              `json:"currentRepo,omitempty"`
	WindowDays         int                 `json:"windowDays"`
	SessionCount       int                 `json:"sessionCount"`
	SessionsLeftOut    int                 `json:"sessionsLeftOut"`
	SlashCommands      []onboardingCommand `json:"slashCommands"`
	MCPServers         []onboardingServer  `json:"mcpServers"`
	SessionDescriptors []onboardingSession `json:"sessionDescriptors"`
}

var mcpToolName = regexp.MustCompile(`^mcp__([a-zA-Z0-9_-]+?)__([a-zA-Z0-9_-]+)$`)

func (m *Module) teamOnboardingPrompt(ctx context.Context, cwd string, now time.Time) (BuiltinPrompt, error) {
	usage, err := m.onboardingUsage(ctx, cwd, now, onboardingWindowDays)
	if err != nil {
		return BuiltinPrompt{}, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(usage); err != nil {
		return BuiltinPrompt{}, err
	}
	days := strconv.Itoa(onboardingWindowDays)
	prompt := builtinPromptText("team_onboarding.md")
	prompt = strings.ReplaceAll(prompt, "{{WINDOW_DAYS}}", days)
	prompt = strings.ReplaceAll(prompt, "{{GUIDE_TEMPLATE}}", builtinPromptText("team_onboarding_guide.md"))
	prompt = strings.ReplaceAll(prompt, "{{USAGE_DATA}}", strings.TrimRight(buf.String(), "\n"))
	return BuiltinPrompt{Name: "team-onboarding", Prompt: prompt + onboardingRefused, AllowedTools: onboardingTools, Effort: "low"}, nil
}

// onboardingUsage scans the workspace's sessions of the last days days
// as Claude Code scans the project's transcripts: slash commands run,
// MCP servers called, and a descriptor (title, first message) per
// session.
func (m *Module) onboardingUsage(ctx context.Context, cwd string, now time.Time, days int) (onboardingUsage, error) {
	u := onboardingUsage{WindowDays: days, SlashCommands: []onboardingCommand{}, MCPServers: []onboardingServer{}, SessionDescriptors: []onboardingSession{}}
	since := now.Add(-time.Duration(days) * 24 * time.Hour)
	list, err := m.app.SessionListFiltered(ctx, application.SessionFilter{WorkspacePath: cwd})
	if err != nil {
		return u, err
	}
	cmds, servers := map[string]int{}, map[string]int{}
	for _, sess := range list {
		if sess.Kind == session.KindSubagent || sess.UpdatedAt.Before(since) {
			continue
		}
		items, err := m.app.ConversationList(ctx, sess.ID, 0, 0)
		if err != nil {
			continue
		}
		u.SessionCount++
		d := onboardingSession{PRNumbers: []int{}, Title: sess.Name}
		for _, it := range items {
			countUsage(it, cmds, servers, &d)
		}
		if d.Title != "" || d.FirstMessage != "" {
			u.SessionDescriptors = append(u.SessionDescriptors, d)
		}
	}
	if len(u.SessionDescriptors) > onboardingMaxSessions {
		sort.SliceStable(u.SessionDescriptors, func(i, j int) bool {
			return u.SessionDescriptors[i].Title != "" && u.SessionDescriptors[j].Title == ""
		})
		u.SessionDescriptors = u.SessionDescriptors[:onboardingMaxSessions]
	}
	for n, c := range cmds {
		u.SlashCommands = append(u.SlashCommands, onboardingCommand{Name: "/" + n, Count: c})
	}
	sort.SliceStable(u.SlashCommands, func(i, j int) bool {
		a, b := u.SlashCommands[i], u.SlashCommands[j]
		return a.Count > b.Count || a.Count == b.Count && a.Name < b.Name
	})
	urls := projectMCPURLs(cwd)
	for n, c := range servers {
		u.MCPServers = append(u.MCPServers, onboardingServer{Name: n, CallCount: c, URLOrigin: urls[n]})
	}
	sort.SliceStable(u.MCPServers, func(i, j int) bool {
		a, b := u.MCPServers[i], u.MCPServers[j]
		return a.CallCount > b.CallCount || a.CallCount == b.CallCount && a.Name < b.Name
	})
	u.GeneratedBy = gitOut(ctx, cwd, "config", "user.name")
	u.CurrentRepo = repoName(gitOut(ctx, cwd, "remote", "get-url", "origin"))
	if u.CurrentRepo == "" {
		u.CurrentRepo = filepath.Base(cwd)
	}
	return u, nil
}

// countUsage adds one item's slash command and MCP calls, and fills the
// session's first message.
func countUsage(it *conversation.Item, cmds, servers map[string]int, d *onboardingSession) {
	switch it.Type {
	case conversation.UserMessage:
		var c struct {
			Text    string `json:"text"`
			Command *struct {
				Name string `json:"name"`
			} `json:"slash_command"`
		}
		if json.Unmarshal(it.Content, &c) != nil {
			return
		}
		if c.Command != nil && c.Command.Name != "" {
			cmds[c.Command.Name]++
			return
		}
		if d.FirstMessage == "" {
			t := strings.ReplaceAll(c.Text, "\n", " ")
			if utf8.RuneCountInString(t) > 3 && !strings.HasPrefix(t, "<") && !strings.HasPrefix(t, "/") {
				d.FirstMessage = clipRunes(t, onboardingFirstMsgMax)
			}
		}
	case "local_command":
		var c struct {
			Command string `json:"command"`
		}
		if json.Unmarshal(it.Content, &c) == nil && c.Command != "" {
			cmds[c.Command]++
		}
	case conversation.ToolCall:
		var c struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(it.Content, &c) == nil {
			if mm := mcpToolName.FindStringSubmatch(c.Name); mm != nil {
				servers[mm[1]]++
			}
		}
	}
}

// clipRunes cuts s to n characters, with "…" when cut.
func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// projectMCPURLs maps the remote servers of the project's .mcp.json to
// their URL origin.
func projectMCPURLs(cwd string) map[string]string {
	out := map[string]string{}
	raw, err := os.ReadFile(filepath.Join(cwd, ".mcp.json"))
	if err != nil {
		return out
	}
	var f struct {
		Servers map[string]struct {
			URL string `json:"url"`
		} `json:"mcpServers"`
	}
	if json.Unmarshal(raw, &f) != nil {
		return out
	}
	for n, s := range f.Servers {
		if u, err := url.Parse(s.URL); err == nil && u.Scheme != "" && u.Host != "" {
			out[n] = u.Scheme + "://" + u.Host
		}
	}
	return out
}

var (
	scpRemote = regexp.MustCompile(`^git@([^:/@]+):(.+?)(?:\.git)?$`)
	urlRemote = regexp.MustCompile(`^(?:https?|ssh)://(?:[^@/?#]*@)?([^/?#@]+)/(.+?)(?:\.git)?$`)
)

// repoName is Claude Code's Lfe: "host/owner/repo" of a git remote, in
// lower case ("" when it is not a remote URL).
func repoName(remote string) string {
	remote = strings.TrimSpace(remote)
	if mm := scpRemote.FindStringSubmatch(remote); mm != nil {
		return strings.ToLower(mm[1] + "/" + mm[2])
	}
	if mm := urlRemote.FindStringSubmatch(remote); mm != nil {
		return strings.ToLower(mm[1] + "/" + mm[2])
	}
	return ""
}
