package sxhhome

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sxh-io/sxh/internal/lockfile"
)

// Global is the content of ~/.sxh.json, the counterpart of Claude Code's
// ~/.claude.json: state of the installation and, under "projects", state
// of each project by its path. Keys this version does not know are kept
// as they are (Extra), so several versions can share the file.
//
// The account keys Claude Code keeps in the same file (oauthAccount,
// userID, cached feature flags, ...) are in account.go: sxh stores them
// and does not use them.
type Global struct {
	// NumStartups counts starts of the terminal client.
	NumStartups int `json:"numStartups"`
	// FirstStartTime (RFC 3339) and FirstStartVersion are those of the
	// first start that wrote the file.
	FirstStartTime    string `json:"firstStartTime,omitempty"`
	FirstStartVersion string `json:"firstStartVersion,omitempty"`
	// LastVersion is the version of the last start.
	LastVersion string `json:"lastVersion,omitempty"`
	// HasCompletedOnboarding and LastOnboardingVersion record that the
	// first-run notice was shown and a provider is configured.
	HasCompletedOnboarding bool   `json:"hasCompletedOnboarding,omitempty"`
	LastOnboardingVersion  string `json:"lastOnboardingVersion,omitempty"`
	// LastReleaseNotesSeen is the version whose release notes were shown.
	LastReleaseNotesSeen string `json:"lastReleaseNotesSeen,omitempty"`
	// VersionBeforeUpdate is the version in use before the last update
	// (Claude Code 2.1.346's key): /changelog draws "You updated from
	// X" above it.
	VersionBeforeUpdate string `json:"versionBeforeUpdate,omitempty"`
	// TipsHistory maps a tip to the start count at which it was last
	// shown; TipLifetimeShownCounts to how often it was shown.
	TipsHistory            map[string]int `json:"tipsHistory,omitempty"`
	TipLifetimeShownCounts map[string]int `json:"tipLifetimeShownCounts,omitempty"`
	// Feature use counters.
	PromptQueueUseCount int `json:"promptQueueUseCount,omitempty"`
	BtwUseCount         int `json:"btwUseCount,omitempty"`
	// MigrationVersion is Claude Code's key for the version its one-time
	// migrations of this file reached. Claude Code 2.1.339 writes 15 at
	// its first start; sxh's file starts at that level (it has nothing
	// older to migrate), so RecordStartup writes the same number when
	// the key is absent and keeps a value it finds.
	MigrationVersion int `json:"migrationVersion,omitempty"`
	// Projects is the per-project state, by absolute path.
	Projects map[string]*Project `json:"projects,omitempty"`

	// Extra holds the keys not listed above.
	Extra map[string]json.RawMessage `json:"-"`
}

// Project is the state of one project in the global file, with Claude
// Code's key names.
type Project struct {
	// AllowedTools is kept for the shape; allow rules live in
	// .sxh/settings.local.json and the daemon's database.
	AllowedTools []string `json:"allowedTools"`
	// HasTrustDialogAccepted mirrors the trust decision of the project
	// (the daemon's workspace_trust table decides).
	HasTrustDialogAccepted bool `json:"hasTrustDialogAccepted"`
	// LastSessionID and the Last* figures describe the session that
	// ended last in the project.
	LastSessionID                     string                `json:"lastSessionId,omitempty"`
	LastGracefulShutdown              *bool                 `json:"lastGracefulShutdown,omitempty"`
	LastVersionBase                   string                `json:"lastVersionBase,omitempty"`
	LastCost                          float64               `json:"lastCost,omitempty"`
	LastAPIDuration                   int64                 `json:"lastAPIDuration,omitempty"`
	LastToolDuration                  int64                 `json:"lastToolDuration,omitempty"`
	LastDuration                      int64                 `json:"lastDuration,omitempty"`
	LastStartTime                     int64                 `json:"lastStartTime,omitempty"`
	LastLinesAdded                    int64                 `json:"lastLinesAdded,omitempty"`
	LastLinesRemoved                  int64                 `json:"lastLinesRemoved,omitempty"`
	LastTotalInputTokens              int64                 `json:"lastTotalInputTokens,omitempty"`
	LastTotalOutputTokens             int64                 `json:"lastTotalOutputTokens,omitempty"`
	LastTotalCacheCreationInputTokens int64                 `json:"lastTotalCacheCreationInputTokens,omitempty"`
	LastTotalCacheReadInputTokens     int64                 `json:"lastTotalCacheReadInputTokens,omitempty"`
	LastTotalWebSearchRequests        int64                 `json:"lastTotalWebSearchRequests,omitempty"`
	LastModelUsage                    map[string]ModelUsage `json:"lastModelUsage,omitempty"`
	LastSessionFirstPrompt            string                `json:"lastSessionFirstPrompt,omitempty"`
	LastSessionModified               int64                 `json:"lastSessionModified,omitempty"`

	// Extra holds the keys not listed above (mcpServers,
	// enabledMcpjsonServers, ...).
	Extra map[string]json.RawMessage `json:"-"`
}

// ModelUsage is one model's share of a session's usage.
type ModelUsage struct {
	InputTokens              int64   `json:"inputTokens"`
	OutputTokens             int64   `json:"outputTokens"`
	CacheReadInputTokens     int64   `json:"cacheReadInputTokens"`
	CacheCreationInputTokens int64   `json:"cacheCreationInputTokens"`
	WebSearchRequests        int64   `json:"webSearchRequests"`
	CostUSD                  float64 `json:"costUSD"`
}

// mergeKnown encodes a struct with the extra keys beside its own.
func mergeKnown(known any, extra map[string]json.RawMessage) ([]byte, error) {
	b, err := json.Marshal(known)
	if err != nil {
		return nil, err
	}
	if len(extra) == 0 {
		return b, nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	for k, v := range extra {
		if _, ok := m[k]; !ok {
			m[k] = v
		}
	}
	return json.Marshal(m)
}

// splitKnown decodes data into known (a pointer to a struct) and returns
// the keys of data the struct has no field for.
func splitKnown(data []byte, known any) (map[string]json.RawMessage, error) {
	if err := json.Unmarshal(data, known); err != nil {
		return nil, err
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(data, &all); err != nil {
		return nil, err
	}
	t := reflect.TypeOf(known).Elem()
	for i := 0; i < t.NumField(); i++ {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		if name != "" && name != "-" {
			delete(all, name)
		}
	}
	if len(all) == 0 {
		return nil, nil
	}
	return all, nil
}

type globalAlias Global
type projectAlias Project

// MarshalJSON writes the known keys and the extra ones.
func (g Global) MarshalJSON() ([]byte, error) { return mergeKnown(globalAlias(g), g.Extra) }

// UnmarshalJSON reads the known keys and keeps the others in Extra.
func (g *Global) UnmarshalJSON(data []byte) error {
	var a globalAlias
	extra, err := splitKnown(data, &a)
	if err != nil {
		return err
	}
	*g = Global(a)
	g.Extra = extra
	return nil
}

// MarshalJSON writes the known keys and the extra ones.
func (p Project) MarshalJSON() ([]byte, error) {
	if p.AllowedTools == nil {
		p.AllowedTools = []string{}
	}
	extra := p.Extra
	if p.LastSessionID != "" {
		// A project that had a session carries every figure of it, zero
		// included, as Claude Code writes them.
		extra = make(map[string]json.RawMessage, len(p.Extra)+len(lastFigures)+1)
		for k, v := range p.Extra {
			extra[k] = v
		}
		for _, k := range lastFigures {
			extra[k] = json.RawMessage("0")
		}
		extra["lastModelUsage"] = json.RawMessage("{}")
	}
	return mergeKnown(projectAlias(p), extra)
}

// lastFigures are the numeric keys of a project's last session.
var lastFigures = []string{
	"lastCost", "lastAPIDuration", "lastAPIDurationWithoutRetries", "lastToolDuration", "lastDuration", "lastLinesAdded", "lastLinesRemoved",
	"lastTotalInputTokens", "lastTotalOutputTokens", "lastTotalCacheCreationInputTokens",
	"lastTotalCacheReadInputTokens", "lastTotalWebSearchRequests",
}

// UnmarshalJSON reads the known keys and keeps the others in Extra.
func (p *Project) UnmarshalJSON(data []byte) error {
	var a projectAlias
	extra, err := splitKnown(data, &a)
	if err != nil {
		return err
	}
	*p = Project(a)
	p.Extra = extra
	return nil
}

// ProjectState returns the state of the project at path, creating it.
func (g *Global) ProjectState(path string) *Project {
	if g.Projects == nil {
		g.Projects = map[string]*Project{}
	}
	p := g.Projects[path]
	if p == nil {
		p = &Project{AllowedTools: []string{}, Extra: map[string]json.RawMessage{}}
		for k, v := range projectDefaults {
			p.Extra[k] = json.RawMessage(v)
		}
		g.Projects[path] = p
	}
	return p
}

// projectDefaults are the keys, beside allowedTools and
// hasTrustDialogAccepted, of the project object Claude Code 2.1.339
// writes when it creates one (live: a folder trusted for the first
// time). An object that is already in the file is not completed.
var projectDefaults = map[string]string{
	"mcpContextUris":                          "[]",
	KeyMCPServers:                             "{}",
	KeyEnabledMcpjsonServers:                  "[]",
	KeyDisabledMcpjsonServers:                 "[]",
	"hasClaudeMdExternalIncludesApproved":     "false",
	"hasClaudeMdExternalIncludesWarningShown": "false",
}

// CurrentMigrationVersion is the migrationVersion of Claude Code
// 2.1.339's global file.
const CurrentMigrationVersion = 15

// Keys of the global file about the installation, with Claude Code's
// names: `sxh install` records a native build as Claude Code's installer
// does ("Set installMethod to "native" and disabled legacy auto-updater
// for protection").
const (
	KeyInstallMethod                 = "installMethod"
	KeyAutoUpdates                   = "autoUpdates"
	KeyAutoUpdatesProtectedForNative = "autoUpdatesProtectedForNative"
	// KeyMessageIdleNotifThresholdMs is how long a session waits for its
	// user before the idle notification (default 60000).
	KeyMessageIdleNotifThresholdMs = "messageIdleNotifThresholdMs"
)

// DefaultMessageIdleNotifThresholdMs is Claude Code's default of
// messageIdleNotifThresholdMs.
const DefaultMessageIdleNotifThresholdMs = 60000

// RecordNativeInstall notes in the global file that the native build was
// installed, with the keys Claude Code's installer writes.
func (l Layout) RecordNativeInstall() error {
	return l.UpdateGlobal(func(g *Global) error {
		g.SetRaw(KeyInstallMethod, json.RawMessage(`"native"`))
		g.SetRaw(KeyAutoUpdates, json.RawMessage("false"))
		g.SetRaw(KeyAutoUpdatesProtectedForNative, json.RawMessage("true"))
		return nil
	})
}

// MessageIdleNotifThreshold is the global file's
// messageIdleNotifThresholdMs (Claude Code's default when the key is
// absent or not a positive number).
func (l Layout) MessageIdleNotifThreshold() time.Duration {
	def := DefaultMessageIdleNotifThresholdMs * time.Millisecond
	g, err := l.ReadGlobal()
	if err != nil {
		return def
	}
	var ms float64
	if raw := g.Raw(KeyMessageIdleNotifThresholdMs); raw == nil || json.Unmarshal(raw, &ms) != nil || ms <= 0 {
		return def
	}
	return time.Duration(ms * float64(time.Millisecond))
}

// RecordReleaseNotesSeen notes the version whose release notes the user
// was shown. When that version differs from the one recorded before, the
// earlier one becomes VersionBeforeUpdate and updated is true (the first
// showing after an update). previous is VersionBeforeUpdate afterwards.
func (l Layout) RecordReleaseNotesSeen(version string) (previous string, updated bool, err error) {
	err = l.UpdateGlobal(func(g *Global) error {
		if g.LastReleaseNotesSeen != "" && g.LastReleaseNotesSeen != version {
			g.VersionBeforeUpdate, updated = g.LastReleaseNotesSeen, true
		}
		g.LastReleaseNotesSeen = version
		previous = g.VersionBeforeUpdate
		return nil
	})
	return previous, updated, err
}

// ReadGlobal reads the global state file of the layout. A missing file
// is an empty state.
func (l Layout) ReadGlobal() (*Global, error) {
	g := &Global{}
	data, err := os.ReadFile(l.GlobalFile())
	if errors.Is(err, os.ErrNotExist) {
		return g, nil
	}
	if err != nil {
		return nil, err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return g, nil
	}
	if err := json.Unmarshal(data, g); err != nil {
		return nil, fmt.Errorf("%s: %w", l.GlobalFile(), err)
	}
	return g, nil
}

// Backup rules of the global state file: a copy of the previous content
// goes to backups/ at most once per backupEvery, and the newest
// backupKeep copies stay (Claude Code keeps five).
const (
	backupEvery = time.Minute
	backupKeep  = 5
)

// UpdateGlobal changes the global state file: it reads it, calls fn and
// writes the result, holding a lock so the terminal client and the
// daemon never lose each other's changes. The file is written with mode
// 0600 through a temporary file. A file that cannot be parsed is not
// overwritten: the error is returned and the file stays for the user to
// repair (its previous versions are in backups/).
func (l Layout) UpdateGlobal(fn func(*Global) error) error {
	path := l.GlobalFile()
	if path == "" || !l.Valid() {
		return errors.New("sxhhome: no home directory")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	// A folder that cannot hold the lock file (read-only, as in a
	// sandbox) leaves the file unlocked, as Claude Code 2.1.348 does
	// ("Fixed ~/.claude.json not being saved, and first-run setup
	// repeating, when the file is writable but its folder is
	// read-only"): seen live, its lock fails with EACCES and the save
	// goes on.
	lock, err := acquireWait(path+".lock", 5*time.Second)
	switch {
	case err == nil:
		defer func() { _ = lock.Release() }()
	case !readOnlyDir(err):
		return err
	}

	prev, rerr := os.ReadFile(path)
	if rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
		return rerr
	}
	g := &Global{}
	if len(strings.TrimSpace(string(prev))) > 0 {
		if err := json.Unmarshal(prev, g); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}
	if err := fn(g); err != nil {
		return err
	}
	next, err := json.MarshalIndent(g, "", "  ")
	if err != nil {
		return err
	}
	next = append(next, '\n')
	if string(next) == string(prev) {
		return nil
	}
	if len(prev) > 0 {
		l.backupGlobal(prev)
	}
	return writeGlobalFile(path, next)
}

// readOnlyDir reports an error of a folder that does not take new files.
func readOnlyDir(err error) bool {
	return errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EROFS)
}

// writeGlobalFile writes the global file through a temporary file and,
// when its folder does not take one but the file itself is writable,
// in place (Claude Code 2.1.351, traced live: the temporary file fails
// with EACCES, then the file is opened read-write and rewritten).
func writeGlobalFile(path string, data []byte) error {
	err := WriteFileAtomic(path, data, 0o600)
	if err == nil || !readOnlyDir(err) {
		return err
	}
	f, oerr := os.OpenFile(path, os.O_RDWR, 0)
	if oerr != nil {
		return err
	}
	_, werr := f.WriteAt(data, 0)
	if werr == nil {
		werr = f.Truncate(int64(len(data)))
	}
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr
}

// backupGlobal keeps the previous content of the global file.
func (l Layout) backupGlobal(prev []byte) {
	dir := l.Backups()
	prefix := filepath.Base(l.GlobalFile()) + ".backup."
	names := backupNames(dir, prefix)
	now := time.Now()
	if n := len(names); n > 0 {
		if ms, err := strconv.ParseInt(strings.TrimPrefix(names[n-1], prefix), 10, 64); err == nil &&
			now.Sub(time.UnixMilli(ms)) < backupEvery {
			return
		}
	}
	if err := WriteFileAtomic(filepath.Join(dir, prefix+strconv.FormatInt(now.UnixMilli(), 10)), prev, 0o600); err != nil {
		return
	}
	names = backupNames(dir, prefix)
	for len(names) > backupKeep {
		_ = os.Remove(filepath.Join(dir, names[0]))
		names = names[1:]
	}
}

// backupNames lists the backups in dir, oldest first.
func backupNames(dir, prefix string) []string {
	ents, _ := os.ReadDir(dir)
	var names []string
	for _, e := range ents {
		if !e.IsDir() && strings.HasPrefix(e.Name(), prefix) {
			names = append(names, e.Name())
		}
	}
	sort.Slice(names, func(i, j int) bool {
		a, _ := strconv.ParseInt(strings.TrimPrefix(names[i], prefix), 10, 64)
		b, _ := strconv.ParseInt(strings.TrimPrefix(names[j], prefix), 10, 64)
		return a < b
	})
	return names
}

// acquireWait takes a lock file, retrying while another process holds it.
func acquireWait(path string, wait time.Duration) (*lockfile.Lock, error) {
	deadline := time.Now().Add(wait)
	for {
		l, err := lockfile.Acquire(path)
		if err == nil {
			return l, nil
		}
		if !errors.Is(err, lockfile.ErrLocked) || time.Now().After(deadline) {
			return nil, err
		}
		time.Sleep(15 * time.Millisecond)
	}
}

// RecordStartup counts a start of the terminal client in the global
// file and returns the state after it. onboarded says that the client
// started ready to work (a model provider is configured): the first
// such start completes the onboarding.
func (l Layout) RecordStartup(version string, now time.Time, onboarded bool) (*Global, error) {
	var out *Global
	err := l.UpdateGlobal(func(g *Global) error {
		g.NumStartups++
		if g.FirstStartTime == "" {
			g.FirstStartTime = now.UTC().Format("2006-01-02T15:04:05.000Z")
			g.FirstStartVersion = version
		}
		if g.MigrationVersion == 0 {
			g.MigrationVersion = CurrentMigrationVersion
		}
		if onboarded && !g.HasCompletedOnboarding {
			g.HasCompletedOnboarding = true
			g.LastOnboardingVersion = version
		}
		g.LastVersion = version
		out = g
		return nil
	})
	return out, err
}

// Keys of the MCP configuration in the global file, with Claude Code's
// names (internal/mcp reads and writes them).
const (
	// KeyMCPServers holds server definitions by name: at the top level
	// the user scope, in a project the local scope.
	KeyMCPServers = "mcpServers"
	// KeyEnabledMcpjsonServers and KeyDisabledMcpjsonServers are the
	// per-project approvals and rejections of .mcp.json servers that
	// older versions wrote here (the settings keys of the same names
	// are the current place); KeyDisabledMcpServers lists the servers
	// switched off for the project (/mcp).
	KeyEnabledMcpjsonServers  = "enabledMcpjsonServers"
	KeyDisabledMcpjsonServers = "disabledMcpjsonServers"
	KeyEnableAllProjectMcp    = "enableAllProjectMcpServers"
	KeyDisabledMcpServers     = "disabledMcpServers"
)

// Raw returns a top-level key this package has no field for (nil when
// absent).
func (g *Global) Raw(key string) json.RawMessage {
	if g == nil {
		return nil
	}
	return g.Extra[key]
}

// SetRaw sets (or with a nil value removes) a top-level key this
// package has no field for.
func (g *Global) SetRaw(key string, value json.RawMessage) {
	if value == nil {
		delete(g.Extra, key)
		return
	}
	if g.Extra == nil {
		g.Extra = map[string]json.RawMessage{}
	}
	g.Extra[key] = value
}

// Project returns the state of the project at path without creating it
// (nil when the file has none).
func (g *Global) Project(path string) *Project {
	if g == nil {
		return nil
	}
	return g.Projects[path]
}

// Raw returns a project key this package has no field for (nil when
// absent).
func (p *Project) Raw(key string) json.RawMessage {
	if p == nil {
		return nil
	}
	return p.Extra[key]
}

// SetRaw sets (or with a nil value removes) a project key this package
// has no field for.
func (p *Project) SetRaw(key string, value json.RawMessage) {
	if value == nil {
		delete(p.Extra, key)
		return
	}
	if p.Extra == nil {
		p.Extra = map[string]json.RawMessage{}
	}
	p.Extra[key] = value
}

// Strings returns a project key that holds a list of strings (nil when
// absent or of another type).
func (p *Project) Strings(key string) []string {
	var out []string
	if raw := p.Raw(key); raw != nil {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

// SetStrings sets a project key to a list of strings.
func (p *Project) SetStrings(key string, list []string) {
	if list == nil {
		list = []string{}
	}
	raw, _ := json.Marshal(list)
	p.SetRaw(key, raw)
}
