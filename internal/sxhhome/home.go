// Package sxhhome is sxh's user-level store: the directory ~/.sxh and the
// file ~/.sxh.json.
//
// The layout mirrors what Claude Code keeps under ~/.claude and in
// ~/.claude.json (docs/cc-parity/claude-storage.md): the same directory
// and file names hold the same kinds of data, so a user (or a tool) that
// knows one finds its way in the other.
//
//	~/.sxh/                        $SXH_CONFIG_DIR replaces it
//	  settings.json                user settings (sessions and the daemon)
//	  tui.json keybindings.json    terminal client preferences
//	  themes/ profiles/            terminal themes, settings profiles
//	  agents/ commands/ skills/    user extensions
//	  plugins/ output-styles/ rules/
//	  history.jsonl                prompt history of every project
//	  paste-cache/                 large pasted texts history.jsonl names
//	  projects/<slug>/             one folder per project
//	    <session>.jsonl            transcript
//	    <session>/subagents/       transcripts of its subagents
//	    <session>/tool-results/    saved tool output
//	    memory/                    the project's memory (MEMORY.md, ...)
//	  todos/ plans/                todo lists and plans of sessions
//	  file-history/<session>/      file versions kept for rewind
//	  shell-snapshots/             captured shell environment
//	  session-env/<session>/       environment files written by hooks
//	  sessions/                    live session registry
//	  jobs/                        state of background sessions
//	  backups/                     previous versions of ~/.sxh.json
//	  debug/ cache/                logs, caches
//	  sxh.db artifacts/ procs/ ... the daemon's own stores (data_dir)
//	~/.sxh.json                    global and per-project state
//
// The package has two parts. This file resolves paths. The rest keeps
// the files: the global state file (global.go), the prompt history
// (history.go) and the account files sxh stores but does not use
// (account.go). sxh reads and writes only these places: the directories
// of versions up to 0.1.27 (~/.config/sxh, ~/.local/state/sxh,
// ~/.local/share/sxh) are not read, moved or linked; a user moves them
// by hand (docs/cc-parity/claude-storage.md §7).
package sxhhome

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
)

// EnvDir names the environment variable that replaces ~/.sxh, as
// CLAUDE_CONFIG_DIR replaces ~/.claude. With it set, the global state
// file is <dir>/.sxh.json.
const EnvDir = "SXH_CONFIG_DIR"

// Names of the entries of the directory. They are Claude Code's names
// wherever Claude Code has the same entry.
const (
	DirName    = ".sxh"
	GlobalName = ".sxh.json"

	SettingsFile = "settings.json"
	// ConfigFile is the daemon configuration of sxh up to 0.1.27. It is
	// no longer read; the name stays so that tools keep off the file.
	ConfigFile      = "config.json"
	TUIFile         = "tui.json"
	KeybindingsFile = "keybindings.json"
	HistoryFile     = "history.jsonl"
	LastCleanupFile = ".last-cleanup"
	CredentialsFile = ".credentials.json"
	DaemonLogFile   = "daemon.log"

	ProjectsDir       = "projects"
	TodosDir          = "todos"
	TasksDir          = "tasks"
	TeamsDir          = "teams"
	PlansDir          = "plans"
	FileHistoryDir    = "file-history"
	ShellSnapshotsDir = "shell-snapshots"
	SessionEnvDir     = "session-env"
	SessionsDir       = "sessions"
	JobsDir           = "jobs"
	BackupsDir        = "backups"
	PasteCacheDir     = "paste-cache"
	ImageCacheDir     = "image-cache"
	DebugDir          = "debug"
	CacheDir          = "cache"
	FeedbackDir       = "feedback-bundles"
	AgentsDir         = "agents"
	CommandsDir       = "commands"
	SkillsDir         = "skills"
	PluginsDir        = "plugins"
	OutputStylesDir   = "output-styles"
	RulesDir          = "rules"
	ThemesDir         = "themes"
	ProfilesDir       = "profiles"
	IDEDir            = "ide"
	StatsigDir        = "statsig"
	TelemetryDir      = "telemetry"

	// Inside projects/<slug>/.
	MemoryDir      = "memory"
	SubagentsDir   = "subagents"
	ToolResultsDir = "tool-results"
	// CustomTitleFile is projects/<slug>/<session>/custom-title.json.
	CustomTitleFile = "custom-title.json"
)

// Dir is sxh's user directory: $SXH_CONFIG_DIR when it is an absolute
// path, else ~/.sxh. It is "" when the home directory is unknown.
func Dir() string {
	if d := os.Getenv(EnvDir); d != "" && filepath.IsAbs(d) {
		return filepath.Clean(d)
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, DirName)
}

// Overridden reports whether $SXH_CONFIG_DIR names the directory.
func Overridden() bool {
	d := os.Getenv(EnvDir)
	return d != "" && filepath.IsAbs(d)
}

// TildeNotice is what sxh says at startup when $SXH_CONFIG_DIR is "~"
// or starts with "~/": only a shell expands "~", so a value that
// reaches sxh with it (set in a settings file, a service unit, or
// quoted) is not a full path. Claude Code 2.1.352 warns for the same
// values of CLAUDE_CONFIG_DIR, with a short line for the terminal
// client and a sentence on standard error for `-p`
// (`CLAUDE_CONFIG_DIR needs a full path · ~ isn't expanded` and
// `CLAUDE_CONFIG_DIR needs a full path. With ~, each project gets its
// own config folder`). It uses the value as a relative folder, hence
// its second sentence; sxh does not use a value that is not absolute
// (Dir), so the sentence names the folder that is used. Both are ""
// for any other value: a plain relative path gets no warning in Claude
// Code either.
func TildeNotice() (short, long string) {
	d := os.Getenv(EnvDir)
	if d != "~" && !strings.HasPrefix(d, "~/") {
		return "", ""
	}
	short = EnvDir + " needs a full path \u00b7 ~ isn't expanded"
	long = EnvDir + " needs a full path. ~ isn't expanded, so " + Dir() + " is used"
	return short, long
}

// GlobalFile is the global state file: ~/.sxh.json, or
// $SXH_CONFIG_DIR/.sxh.json when the directory is overridden (Claude
// Code keeps .claude.json inside $CLAUDE_CONFIG_DIR the same way).
func GlobalFile() string {
	if Overridden() {
		return filepath.Join(Dir(), GlobalName)
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, GlobalName)
}

// Path joins elements below Dir ("" when Dir is unknown).
func Path(elem ...string) string {
	d := Dir()
	if d == "" {
		return ""
	}
	return filepath.Join(append([]string{d}, elem...)...)
}

// Default is the layout rooted at Dir.
func Default() Layout { return Layout{Root: Dir(), Global: GlobalFile()} }

// Layout names the files of one store. The terminal client uses Default;
// the daemon uses its data directory (which is Dir unless data_dir or
// SXH_DATA_DIR moves it), so one setting moves everything the daemon
// writes.
type Layout struct {
	// Root is the directory (~/.sxh).
	Root string
	// Global is the global state file (~/.sxh.json); "" selects
	// Root/.sxh.json.
	Global string
}

// At is the layout of a directory other than the default one: its
// global state file is inside it.
func At(root string) Layout {
	return Layout{Root: root, Global: filepath.Join(root, GlobalName)}
}

// For is the layout the daemon uses for a data directory: the default
// layout (with ~/.sxh.json) when dataDir is the default directory, else
// a self-contained one.
func For(dataDir string) Layout {
	if dataDir == "" {
		return Default()
	}
	if d := Dir(); d != "" && filepath.Clean(dataDir) == d {
		return Default()
	}
	return At(dataDir)
}

// Valid reports whether the layout has a directory.
func (l Layout) Valid() bool { return l.Root != "" }

// Join joins elements below the root.
func (l Layout) Join(elem ...string) string {
	return filepath.Join(append([]string{l.Root}, elem...)...)
}

// GlobalFile is the layout's global state file.
func (l Layout) GlobalFile() string {
	if l.Global != "" {
		return l.Global
	}
	return filepath.Join(l.Root, GlobalName)
}

// History is the prompt history file.
func (l Layout) History() string { return l.Join(HistoryFile) }

// PasteCache is the directory of large pasted texts.
func (l Layout) PasteCache() string { return l.Join(PasteCacheDir) }

// Projects is the directory of the per-project folders.
func (l Layout) Projects() string { return l.Join(ProjectsDir) }

// Project is the folder of the project at path.
func (l Layout) Project(path string) string { return l.Join(ProjectsDir, ProjectSlug(path)) }

// ProjectNamed is the folder of the project at path for a session whose
// environment names it (ProjectDirName): projects/<name> when name is
// not empty, Project(path) otherwise.
func (l Layout) ProjectNamed(path, name string) string {
	if name != "" {
		return l.Join(ProjectsDir, name)
	}
	return l.Project(path)
}

// Transcript is the transcript file of a session of the project at path.
func (l Layout) Transcript(project, sessionID string) string {
	return filepath.Join(l.Project(project), sessionID+".jsonl")
}

// SessionDir is the folder of a session's side files (subagent
// transcripts, saved tool output, custom-title.json).
func (l Layout) SessionDir(project, sessionID string) string {
	return filepath.Join(l.Project(project), sessionID)
}

// SubagentTranscript is the transcript of a subagent of a session.
func (l Layout) SubagentTranscript(project, parentSessionID, agentID string) string {
	return filepath.Join(l.SessionDir(project, parentSessionID), SubagentsDir, "agent-"+agentID+".jsonl")
}

// SubagentMeta is the description file beside a subagent's transcript.
func (l Layout) SubagentMeta(project, parentSessionID, agentID string) string {
	return filepath.Join(l.SessionDir(project, parentSessionID), SubagentsDir, "agent-"+agentID+".meta.json")
}

// ToolResults is the folder of a session's saved tool output.
func (l Layout) ToolResults(project, sessionID string) string {
	return filepath.Join(l.SessionDir(project, sessionID), ToolResultsDir)
}

// CustomTitle is the file holding the name a user gave a session.
func (l Layout) CustomTitle(project, sessionID string) string {
	return filepath.Join(l.SessionDir(project, sessionID), CustomTitleFile)
}

// ProjectMemory is the memory folder of the project at path.
func (l Layout) ProjectMemory(path string) string {
	return filepath.Join(l.Project(path), MemoryDir)
}

// Todos is the todo list file of a session (Claude Code's
// todos/<session>-agent-<session>.json).
func (l Layout) Todos(sessionID string) string {
	return l.Join(TodosDir, sessionID+"-agent-"+sessionID+".json")
}

// Tasks is the folder of a session's task files (one <n>.json each).
func (l Layout) Tasks(sessionID string) string { return l.Join(TasksDir, sessionID) }

// Plan is the plan file of a session.
func (l Layout) Plan(sessionID string) string { return l.Join(PlansDir, sessionID+".md") }

// FileHistory is the folder of the file versions kept for a session.
func (l Layout) FileHistory(sessionID string) string { return l.Join(FileHistoryDir, sessionID) }

// ShellSnapshots is the folder of captured shell environments.
func (l Layout) ShellSnapshots() string { return l.Join(ShellSnapshotsDir) }

// SessionEnv is the folder of the environment files hooks write for a
// session.
func (l Layout) SessionEnv(sessionID string) string { return l.Join(SessionEnvDir, sessionID) }

// Job is the folder of a background session's state.
func (l Layout) Job(short string) string { return l.Join(JobsDir, short) }

// Backups is the folder of previous versions of the global state file.
func (l Layout) Backups() string { return l.Join(BackupsDir) }

// Debug is the folder of logs.
func (l Layout) Debug() string { return l.Join(DebugDir) }

// LastCleanup is the marker file of the retention sweep.
func (l Layout) LastCleanup() string { return l.Join(LastCleanupFile) }

// maxSlug bounds a project folder name; longer paths keep their start
// and end with a hash of the whole path.
const maxSlug = 200

// ProjectDirName checks a value of CLAUDE_CODE_PROJECT_DIR_NAME as
// Claude Code 2.1.337 does (ECl): 1 to 64 letters, digits, "_" or "-",
// and not a reserved Windows device name. It returns the name, or ""
// for a value that is not accepted (the folder is then named after the
// project path, ProjectSlug).
func ProjectDirName(v string) string {
	if v == "" || len(v) > 64 {
		return ""
	}
	for _, r := range v {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
		default:
			return ""
		}
	}
	switch l := strings.ToLower(v); {
	case l == "con", l == "prn", l == "aux", l == "nul":
		return ""
	case len(l) == 4 && (strings.HasPrefix(l, "com") || strings.HasPrefix(l, "lpt")) && l[3] >= '0' && l[3] <= '9':
		return ""
	}
	return v
}

// ProjectSlug is the folder name of a project path under projects/:
// every character that is not a letter or a digit becomes "-", as Claude
// Code names its project folders (/home/me/my_app -> -home-me-my-app).
func ProjectSlug(path string) string {
	path = filepath.Clean(path)
	var b strings.Builder
	b.Grow(len(path))
	for _, r := range path {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	slug := b.String()
	if len(slug) <= maxSlug {
		return slug
	}
	sum := sha256.Sum256([]byte(path))
	return slug[:maxSlug] + "-" + hex.EncodeToString(sum[:6])
}
