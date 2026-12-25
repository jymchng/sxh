package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/lockfile"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/version"
)

// The auto-updater of the interactive sxh (OWN-101, docs/cc-parity/
// settings-reload.md §5 row 4), Claude Code's native auto-updater
// (bundle 2.1.337 `mn`, strings checked in 2.1.353): the TUI checks at
// start and every 30 minutes; a newer release of the channel
// (autoUpdatesChannel) is installed in the background, under a lock so
// that two sxh processes do not install at once, and the running sxh
// keeps its version: the footer then reads `Update installed · Restart
// to update`, or `Auto-update failed · Run sxh doctor`. sxh-daemon,
// whose binary the install replaces too, restarts onto it by itself
// once no turn runs (cmd/sxh-daemon/autorestart.go).
//
// It is off with DISABLE_AUTOUPDATER or DISABLE_UPDATES (the
// environment or a settings file's env), with
// CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC, with autoUpdates false in
// ~/.sxh.json for an install that is not native (Claude Code's FC), and
// for a development build (no release commit stamped).

// Auto-update outcomes (AutoUpdateResult.Status).
const (
	AutoUpdateSuccess   = "success"        // installed; restart to use it
	AutoUpdateFailed    = "install_failed" // the check or the install failed
	AutoUpdateUpToDate  = "up_to_date"
	AutoUpdateSkipped   = "skipped"         // minimumVersion, requiredMaximumVersion, stable channel behind
	AutoUpdateDisabled  = "disabled"        // Disabled names why
	AutoUpdateLocked    = "lock_contention" // another sxh is installing
	AutoUpdateThrottled = "throttled"       // checked less than 5 minutes ago
)

// AutoUpdateResult is the outcome of one AutoUpdate.
type AutoUpdateResult struct {
	Status string
	// Version is the release installed (success) or found.
	Version string
	// Disabled names what turned the updater off.
	Disabled string
	// Err is the failure (install_failed).
	Err string
}

// AutoUpdateThrottle is Claude Code's minimum time between two checks
// of one process (Mt, 300000 ms).
const AutoUpdateThrottle = 5 * time.Minute

// AutoUpdateInterval is Claude Code's period of the check (1800000 ms).
const AutoUpdateInterval = 30 * time.Minute

var (
	autoUpdateMu   sync.Mutex
	lastAutoUpdate time.Time
)

// autoUpdateLock is the lock file of an install in progress.
var autoUpdateLock = func() string {
	if d := sxhhome.Dir(); d != "" {
		return filepath.Join(d, "update.lock")
	}
	return ""
}

// autoUpdateGlobal reads ~/.sxh.json (tests replace it).
var autoUpdateGlobal = func() *sxhhome.Global {
	g, err := sxhhome.Default().ReadGlobal()
	if err != nil {
		return nil
	}
	return g
}

// envTrue is Claude Code's truthy reading of a switch variable.
func envTrue(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// AutoUpdateOff reports why the auto-updater is off ("" when it is
// on): Claude Code's FC, in its order.
func AutoUpdateOff(getenv func(string) string, u *UpdaterSettings, g *sxhhome.Global) string {
	env := func(k string) string {
		if v := getenv(k); v != "" {
			return v
		}
		if u != nil {
			return u.Env[k]
		}
		return ""
	}
	if envTrue(env("DISABLE_UPDATES")) {
		return "DISABLE_UPDATES"
	}
	if envTrue(env("DISABLE_AUTOUPDATER")) {
		return "DISABLE_AUTOUPDATER"
	}
	if getenv("CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC") != "" {
		return "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"
	}
	if g != nil {
		var on, protected bool
		var method string
		auto := g.Raw(sxhhome.KeyAutoUpdates)
		_ = json.Unmarshal(g.Raw(sxhhome.KeyInstallMethod), &method)
		_ = json.Unmarshal(g.Raw(sxhhome.KeyAutoUpdatesProtectedForNative), &protected)
		if auto != nil && json.Unmarshal(auto, &on) == nil && !on && (method != "native" || !protected) {
			return "config"
		}
	}
	// A build without a version, or without the commit the release
	// workflow stamps (a source or test build), is a development build:
	// it never updates itself, so no test or local build reaches the
	// release site.
	if _, ok := parseVersion(version.String()); !ok || version.Commit == "" || version.Commit == "none" {
		return "development build"
	}
	return ""
}

// AutoUpdate is one check of the auto-updater: it installs a newer
// release of the channel into the directory of the running sxh, both
// binaries, as `sxh update` does. It never prints.
func AutoUpdate(ctx context.Context) AutoUpdateResult {
	autoUpdateMu.Lock()
	if !lastAutoUpdate.IsZero() && time.Since(lastAutoUpdate) < AutoUpdateThrottle {
		autoUpdateMu.Unlock()
		return AutoUpdateResult{Status: AutoUpdateThrottled}
	}
	lastAutoUpdate = time.Now()
	autoUpdateMu.Unlock()

	cur := version.String()
	g := autoUpdateGlobal()
	if why := AutoUpdateOff(os.Getenv, nil, g); why != "" {
		// Off whatever the settings say (the environment, the global
		// configuration, a development build): the settings are not
		// read, which costs a child process at every start (OWN-121).
		return AutoUpdateResult{Status: AutoUpdateDisabled, Disabled: why}
	}
	u, err := loadUpdater(ctx, "")
	if err != nil {
		return AutoUpdateResult{Status: AutoUpdateFailed, Err: err.Error()}
	}
	if why := AutoUpdateOff(os.Getenv, u, g); why != "" {
		return AutoUpdateResult{Status: AutoUpdateDisabled, Disabled: why}
	}
	tag, err := latestTag(ctx)
	if err != nil {
		return AutoUpdateResult{Status: AutoUpdateFailed, Err: err.Error()}
	}
	latest := strings.TrimPrefix(tag, "v")
	if !newer(latest, cur) {
		// The stable channel behind the running build is skipped too.
		return AutoUpdateResult{Status: AutoUpdateUpToDate, Version: latest}
	}
	if why := updateBlocked(latest, u); why != "" {
		return AutoUpdateResult{Status: AutoUpdateSkipped, Version: latest, Err: why}
	}
	if p := autoUpdateLock(); p != "" {
		_ = os.MkdirAll(filepath.Dir(p), 0o700)
		l, err := lockfile.Acquire(p)
		if errors.Is(err, lockfile.ErrLocked) {
			return AutoUpdateResult{Status: AutoUpdateLocked, Version: latest}
		}
		if err == nil {
			defer func() { _ = l.Release() }()
		}
	}
	dir, err := installDir()
	if err != nil {
		return AutoUpdateResult{Status: AutoUpdateFailed, Version: latest, Err: err.Error()}
	}
	if err := installRelease(ctx, tag, dir); err != nil {
		return AutoUpdateResult{Status: AutoUpdateFailed, Version: latest, Err: err.Error()}
	}
	return AutoUpdateResult{Status: AutoUpdateSuccess, Version: latest}
}
