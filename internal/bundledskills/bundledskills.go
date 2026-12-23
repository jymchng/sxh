// Package bundledskills holds the skills that ship with sxh, as Claude
// Code 2.1.337 ships its bundled skills (registered with a name, a menu
// description, the description and when-to-use text the model reads, and
// a prompt generated at each invocation).
//
// The texts are Claude Code's, with the substitutions the parity rules
// allow ("Claude Code" -> "sxh", ~/.claude -> ~/.sxh, .claude/ ->
// .sxh/, "Claude" the assistant -> "the model", the claude command ->
// sxh). They live under skills/ and are embedded. A skill with files
// (dataviz, verify, run, run-skill-generator, claude-api,
// plugin-authoring) has them written once per daemon to a private
// directory, and its prompt then starts with "Base directory for this
// skill: <dir>", as in Claude Code. The claude-api and plugin-authoring
// files are Claude Code 2.1.354's, unchanged (Anthropic's API reference
// and Claude Code's mod engine, which sxh does not have).
//
// keybindings-help's tables are sxh's keymap (keybindings_test.go
// regenerates them); init's prompt is instructions.InitPrompt
// (AGENTS.md).
//
// artifacts.go holds the Artifact and DesignSync companions
// (artifact-design, artifact-diagramming, design-sync), registered by the
// application with their gates.
//
// Claude Code's bundled skills that are not here: schedule (cloud
// scheduled tasks), the claude-in-chrome and Claude Design skills
// (Anthropic services); workflow-authoring, deep-research and
// code-review are other work areas.
package bundledskills

import (
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/sxh-io/sxh/internal/version"
)

//go:embed skills
var texts embed.FS

// text returns an embedded text (skills/<name>).
func text(name string) string {
	b, err := texts.ReadFile("skills/" + name)
	if err != nil {
		panic("bundledskills: missing text " + name)
	}
	return string(b)
}

// Skill is one bundled skill.
type Skill struct {
	Name string
	// MenuDescription is the "/" menu's text; Description (and
	// WhenToUse) is what the model reads in the skill listing.
	MenuDescription string
	Description     string
	WhenToUse       string
	ArgumentHint    string
	Aliases         []string
	AllowedTools    []string
	// DisableModelInvocation keeps the skill out of the model's listing
	// (the user can still run /name).
	DisableModelInvocation bool
	// ModelOnly keeps the user from running /name: only the model
	// invokes the skill (Claude Code's userInvocable: false).
	ModelOnly bool
	// SurvivesKillSwitch keeps the skill when disableBundledSkills is
	// on (Claude Code's survivesBundledKillSwitch: /doctor).
	SurvivesKillSwitch bool
	// Files are the skill's reference files, by slash path ("" none).
	Files string
	// TerminalFiles gives the files only to a session a terminal draws: a
	// -p run has their text in the prompt (Claude Code's update-config,
	// 2.1.354, live, zst).
	TerminalFiles bool
	// TerminalText rewrites the files for a session a terminal draws (nil
	// when every session has the same files).
	TerminalText *strings.Replacer
	// Gate names the switch a skill that ships off waits for ("" for a
	// skill that is always offered): GateGit, GateCowork, GateEvalBuilder.
	Gate string
	// DisallowedTools are the rules that refuse a tool call while the
	// skill runs.
	DisallowedTools []string
	// ClosedToRepositories keeps a project skill from taking the name.
	ClosedToRepositories bool
	// Shell marks a prompt with "!`command`" expansions, which Env.Shell
	// runs.
	Shell bool
	// Prompt renders the prompt of one invocation.
	Prompt func(Env) string
	// TypedArgsHint is shown while the user types the skill's arguments
	// (Claude Code's onUserTypedArgs), "" when none.
	TypedArgsHint func(Env) string
}

// Env is what a prompt may depend on. The daemon fills it for the
// session that runs the skill.
type Env struct {
	// Args are the arguments as typed (or passed by the model).
	Args string
	// Dir is the directory the skill's files were written to ("" when the
	// skill has none, or they could not be written).
	Dir string
	// Facts answers the session-dependent questions (nil: defaults).
	Facts Facts
	// Shell runs the "!`command`" expansions of a template and returns
	// it with their output (nil: the expansions stay as written).
	Shell func(template string) string
}

// Facts are the session facts the prompts use. Every method must be
// cheap and safe to call more than once.
type Facts interface {
	// Workspace is the session's working directory.
	Workspace() string
	// UserDir is the user configuration directory (~/.sxh).
	UserDir() string
	// GitRepo reports whether the workspace is inside a git repository.
	GitRepo() bool
	// WorktreeHook reports whether WorktreeCreate hooks are configured.
	WorktreeHook() bool
	// AgentTool reports whether the session's model has the Agent tool.
	AgentTool() bool
	// Debug turns on the session's debug log and describes it.
	Debug() DebugLog
	// LoopFile returns loop.md (the project's .sxh/loop.md, else
	// ~/.sxh/loop.md), ok=false when there is none.
	LoopFile() (LoopFile, bool)
}

// DebugLog describes a session's debug log for /debug. The daemon
// turns the log on when it fills it.
type DebugLog struct {
	// Path of the session's debug log.
	Path string
	// WasOn is true when debug logging was already on before /debug.
	WasOn bool
	// Log is the end of the session's log.
	Log FileTail
	// DaemonLock and DaemonStatus are the daemon's lock and status files
	// (Claude Code's daemon.lock and daemon.status.json); Missing when
	// absent.
	DaemonLock, DaemonStatus FileTail
	// DaemonLog is the end of the daemon's log, at DaemonLogPath.
	DaemonLogPath string
	DaemonLog     FileTail
	// RosterPath and JobsDir are the other daemon state on disk.
	RosterPath, JobsDir string
	// Settings are the user, project and local settings file paths.
	UserSettings, ProjectSettings, LocalSettings string
}

// FileTail is the end of a file as read for /debug.
type FileTail struct {
	Missing bool
	Err     error
	// Content is the last bytes read (at most 64 KiB); Size the file's.
	Content string
	Size    int64
}

// LoopFile is a loop-tasks file.
type LoopFile struct {
	Path    string
	Content string
}

// All lists the bundled skills in Claude Code's registration order
// (which is also the order of the model's skill listing).
func All() []Skill {
	return append([]Skill{dataviz(), updateConfig(), verify(), debug(), simplify(), batch(), fewerPermissionPrompts(), doctor(), loop(), run(), runSkillGenerator(), keybindingsHelp(), claudeAPI(), pluginAuthoring(), initSkill()}, Gated()...)
}

// registrationOrder is Claude Code 2.1.339's order of its bundled
// skills in the model's listing, sxh's own included (workflow-authoring
// and code-review come from other packages; Claude Code's that sxh does
// not ship are kept so the ranks stay its), then init, its built-in
// prompt command listed after them (before security-review, which ranks
// last).
var registrationOrder = []string{
	"dataviz", "update-config", "keybindings-help", "code-review", "verify", "debug", "simplify", "batch",
	"fewer-permission-prompts", "doctor", "loop", "claude-api", "workflow-authoring", "run", "plugin-authoring", "run-skill-generator",
	"init",
}

// Rank is a bundled skill's place in Claude Code's registration order
// (which is the order of the model's skill listing); a name Claude
// Code does not register ranks after all of them.
func Rank(name string) int {
	for i, n := range registrationOrder {
		if n == name {
			return i
		}
	}
	return len(registrationOrder)
}

// Lookup returns the bundled skill with this name or alias.
func Lookup(name string) (Skill, bool) {
	for _, s := range All() {
		if s.Name == name {
			return s, true
		}
		for _, a := range s.Aliases {
			if a == name {
				return s, true
			}
		}
	}
	return Skill{}, false
}

// Render is the prompt of one invocation: Claude Code's
// "Base directory for this skill: <dir>" line first when the skill has
// files (written now if needed), then the generated prompt.
func (s Skill) Render(args string, facts Facts) string {
	return s.RenderWith(Env{Args: args, Facts: facts})
}

// RenderWith is Render with the whole Env given (Dir is filled here).
func (s Skill) RenderWith(env Env) string {
	if s.FilesFor(env.Facts) {
		if dir, err := ExtractFor(s, env.Facts); err == nil {
			env.Dir = dir
		}
	}
	out := s.Prompt(env)
	if env.Dir != "" {
		out = "Base directory for this skill: " + env.Dir + "\n\n" + out
	}
	return out
}

// FilesFor reports whether an invocation with these facts names the
// skill's files.
func (s Skill) FilesFor(facts Facts) bool {
	if s.Files == "" || !s.TerminalFiles {
		return s.Files != ""
	}
	return inTerminal(facts)
}

func inTerminal(facts Facts) bool {
	t, ok := facts.(TerminalFacts)
	return ok && t.Terminal()
}

// FileList returns the skill's files by slash path.
func (s Skill) FileList() map[string]string {
	if s.Files == "" {
		return nil
	}
	root := "skills/" + s.Files
	out := map[string]string{}
	_ = fs.WalkDir(texts, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := texts.ReadFile(p)
		if err == nil {
			out[strings.TrimPrefix(p, root+"/")] = string(b)
		}
		return nil
	})
	return out
}

// Root of the extracted files, as Claude Code's
// <tmp>/claude-<uid>/bundled-skills/<version>/<nonce>: one random
// directory per daemon process, so a stale or foreign copy is never
// trusted.
var (
	rootMu   sync.Mutex
	rootDir  string
	written  = map[string]string{}
	tempBase = os.TempDir
)

func extractRoot() string {
	if rootDir == "" {
		nonce := make([]byte, 16)
		_, _ = rand.Read(nonce)
		rootDir = filepath.Join(tempBase(), fmt.Sprintf("sxh-%d", os.Getuid()), "bundled-skills", version.String(), hex.EncodeToString(nonce))
	}
	return rootDir
}

// Extract writes the files a -p session gets; see ExtractFor.
func Extract(s Skill) (string, error) { return ExtractFor(s, nil) }

// ExtractFor writes the skill's files for a session (once per process; again when the
// directory was removed) and returns their directory. Directories are
// 0700 and files 0600, as in Claude Code; an existing file must hold the
// same content.
func ExtractFor(s Skill, facts Facts) (string, error) {
	files := s.FileList()
	if len(files) == 0 {
		return "", errors.New("no files")
	}
	rootMu.Lock()
	defer rootMu.Unlock()
	root, key := extractRoot(), s.Name
	if s.TerminalText != nil && inTerminal(facts) {
		// A directory of their own: both kinds of session run at once.
		sum := sha256.Sum256([]byte(root))
		root, key = filepath.Join(filepath.Dir(root), hex.EncodeToString(sum[:16])), key+" terminal"
		for rel, body := range files {
			files[rel] = s.TerminalText.Replace(body)
		}
	}
	dir := filepath.Join(root, s.Name)
	if d, ok := written[key]; ok {
		if _, err := os.Stat(d); err == nil {
			return d, nil
		}
	}
	for rel, body := range files {
		clean := path.Clean(rel)
		if path.IsAbs(clean) || strings.HasPrefix(clean, "../") || clean == ".." {
			return "", errors.New("bundled file path escapes its extraction dir")
		}
		p := filepath.Join(dir, filepath.FromSlash(clean))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return "", err
		}
		if old, err := os.ReadFile(p); err == nil {
			if string(old) != body {
				return "", fmt.Errorf("bundled skill %s: %s exists with other content", s.Name, p)
			}
			continue
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			return "", err
		}
	}
	written[key] = dir
	return dir, nil
}

// withRequest appends Claude Code's "## User Request" section when
// there are arguments.
func withRequest(body, args string) string {
	if args == "" {
		return body
	}
	return body + "\n\n## User Request\n\n" + args
}
