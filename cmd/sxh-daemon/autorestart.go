package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/version"
)

// Automatic restarts (OWN-101, docs/cc-parity/settings-reload.md §5
// rows 1, 3 and 4). Claude Code is one process that applies every
// setting while it runs; sxh-daemon reads its own configuration (the
// daemon-level keys) once, at start. So that an edit applies without a
// manual `sxh daemon restart`, the daemon watches what it read and,
// once no turn runs, restarts itself with the hand-over of `sxh daemon
// restart` (restart.go: the sockets stay, clients stay attached):
//
//   - an edit of a daemon-level key (providers, daemon, apiKeyHelper,
//     customHeadersHelper, proxyAuthHelper) in the files the daemon
//     reads them from: the user file, the flag settings file, the
//     managed file and its drop-ins (config.RuntimeSources);
//   - a first provider key while no provider is configured (the
//     "unconfigured" placeholder): a key stored with `sxh auth set`, an
//     apiKeyHelper, or ANTHROPIC_API_KEY / ANTHROPIC_AUTH_TOKEN in a
//     settings file's env, which the next daemon detects;
//   - its own binary replaced (an install, `sxh update`, a rebuild), not
//     by an older version.
//
// The files are checked every second, as the settings module polls
// them; an edit counts once the files have stayed the same for one
// check (Claude Code waits for a file to be stable for 1 s). An edit
// that does not load (config.LoadRuntime fails) changes nothing: the
// daemon keeps its configuration and says so. A change is restarted for
// once: the successor is told which change it was started for
// (envRestartTarget) and never restarts again for it, and a restart
// that failed is not tried again for the same change.

// envAutoRestart = "0" turns the automatic restarts off.
const envAutoRestart = "SXH_DAEMON_AUTO_RESTART"

// envRestartTarget names, in the successor's environment, the change an
// automatic restart was made for. The successor reads it and removes it
// from its environment at start.
const envRestartTarget = "SXH_DAEMON_RESTART_TARGET"

// daemonLevelKeys are the settings keys the daemon reads only at start
// (settings.ReadAtDaemonStart).
var daemonLevelKeys = []string{
	config.KeyProviders, config.KeyDaemon, config.KeyAPIKeyHelper,
	config.KeyCustomHeadersHelper, config.KeyProxyAuthHelper,
}

// Restart reasons (runtime.restarting reason).
const (
	reasonSettings = "settings"
	reasonProvider = "provider"
	reasonBinary   = "binary"
)

// autoRestarter watches the daemon's configuration and binary.
type autoRestarter struct {
	log *slog.Logger
	// flag is the daemon's flag settings (a file or a JSON object).
	flag string
	// load reads the configuration as the next daemon would.
	load func() (*config.Config, error)
	// keys reads the daemon-level keys (daemonKeyValues).
	keys func() (map[string]string, error)
	// storedOrEnvKey reports a provider key the next daemon would detect
	// from a settings file's env.
	envKey func() bool
	// sig returns the files' state (sizes, times), cheap to read.
	sig func() string
	// idle reports that no turn runs.
	idle func(ctx context.Context) bool
	// notify tells the attached clients.
	notify func(ctx context.Context, n application.DaemonRestartNotice)
	// request asks the main loop to restart; false when a restart is
	// already under way.
	request func(restartRequest) bool
	// probe reads the version of a binary.
	probe func(ctx context.Context, bin string) (string, error)
	// fileID identifies the binary file.
	fileID func(path string) (string, error)

	// What this daemon runs.
	baseline     map[string]string
	unconfigured bool
	exe, exeID   string
	// startedFor is the change this daemon was started for (env).
	startedFor string

	// interval is the check period; providerEvery and binaryEvery how
	// often a daemon without a provider looks for a key and the binary
	// is checked.
	interval, providerEvery, binaryEvery time.Duration

	// mu guards the state below: tick runs on the watcher's goroutine,
	// restartFailed on the main loop's.
	mu           sync.Mutex
	lastSig      string
	dirty        bool
	lastProvider time.Time
	lastBinary   time.Time
	binSeen      string

	pending  *autoTarget
	inflight *autoTarget
	failed   map[string]bool
	warned   map[string]bool
}

// autoTarget is one restart to make.
type autoTarget struct {
	key      string // identifies the change (startedFor, failed)
	reason   string
	keys     []string
	version  string
	notified bool // the pending notice was sent
}

// newAutoRestarter builds the watcher of a daemon started with cfg
// (its configuration) from the flag settings flag.
func newAutoRestarter(log *slog.Logger, app *application.Services, cfg *config.Config, flag string, request func(restartRequest) bool) *autoRestarter {
	a := &autoRestarter{
		log: log, flag: flag,
		load:   func() (*config.Config, error) { return config.LoadRuntime(flag, nil) },
		keys:   func() (map[string]string, error) { return daemonKeyValues(flag) },
		envKey: settingsEnvProviderKey,
		idle: func(ctx context.Context) bool {
			qctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			active, err := app.SessionList(qctx, []string{"ACTIVE"}, 1)
			return err == nil && len(active) == 0
		},
		notify:        app.NotifyDaemonRestart,
		request:       request,
		probe:         version.ProbeVersion,
		fileID:        version.FileID,
		unconfigured:  cfg.Unconfigured(),
		interval:      time.Second,
		providerEvery: 10 * time.Second,
		binaryEvery:   5 * time.Second,
		failed:        map[string]bool{},
		warned:        map[string]bool{},
	}
	a.sig = func() string { return sourcesSignature(flag, a.unconfigured) }
	return a
}

// takeRestartTarget reads and removes envRestartTarget.
func takeRestartTarget() string {
	v := os.Getenv(envRestartTarget)
	_ = os.Unsetenv(envRestartTarget)
	return v
}

// autoRestartOff reports SXH_DAEMON_AUTO_RESTART=0 (or false, off, no).
func autoRestartOff() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(envAutoRestart))) {
	case "0", "false", "off", "no":
		return true
	}
	return false
}

// start records what the daemon runs: the daemon-level keys and the
// files' signature, read before its configuration was loaded (a change
// made in between then restarts once more rather than being missed),
// and the binary. Keys that could not be read (nil) leave the baseline
// empty: the first successful read becomes it (no restart for a state
// the daemon may already run).
func (a *autoRestarter) start(keys map[string]string, sig, exe string) {
	a.baseline = keys
	a.lastSig = sig
	a.exe = exe
	if exe != "" {
		a.exeID, _ = a.fileID(exe)
	}
	now := time.Now()
	a.lastProvider, a.lastBinary = now, now
}

// run checks every interval until ctx ends.
func (a *autoRestarter) run(ctx context.Context) {
	t := time.NewTicker(a.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			a.tick(ctx, time.Now())
		}
	}
}

// tick is one check.
func (a *autoRestarter) tick(ctx context.Context, now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.inflight != nil {
		return // the main loop is handing over
	}
	if s := a.sig(); s != a.lastSig {
		// Changed: wait until the files stay the same for one check.
		a.lastSig, a.dirty = s, true
	} else if a.dirty {
		a.dirty = false
		a.evaluate(ctx)
	} else if a.unconfigured && now.Sub(a.lastProvider) >= a.providerEvery {
		// A key stored with `sxh auth set` is not a file change.
		a.lastProvider = now
		a.evaluate(ctx)
	}
	if a.exe != "" && a.exeID != "" && now.Sub(a.lastBinary) >= a.binaryEvery {
		a.lastBinary = now
		a.checkBinary(ctx)
	}
	if a.pending != nil {
		a.restartWhenIdle(ctx)
	}
}

// evaluate compares the configuration on disk with the running one.
func (a *autoRestarter) evaluate(ctx context.Context) {
	cfg, err := a.load()
	var keys map[string]string
	if err == nil {
		keys, err = a.keys()
	}
	if err != nil {
		// Keep the last valid configuration (Claude Code keeps a file's
		// last valid settings); a pending settings change is dropped, as
		// the files no longer hold it.
		if a.pending != nil && a.pending.reason != reasonBinary {
			a.pending = nil
		}
		msg := err.Error()
		if !a.warned["invalid:"+msg] {
			a.warned["invalid:"+msg] = true
			a.log.Warn("daemon settings changed but do not load; sxh-daemon keeps its configuration", "err", msg)
			a.notify(ctx, application.DaemonRestartNotice{
				Reason: reasonSettings, Phase: application.RestartInvalid,
				Message: "sxh-daemon settings have an error and didn't load · run sxh doctor",
			})
		}
		return
	}
	if a.baseline == nil {
		a.baseline = keys
		return
	}
	changed := changedKeys(a.baseline, keys)
	provider := a.unconfigured && (!cfg.Unconfigured() || a.envKey())
	if len(changed) == 0 && !provider {
		if a.pending != nil && a.pending.reason != reasonBinary {
			a.pending = nil // edited back
		}
		return
	}
	key := targetKey(keys, provider)
	if key == a.startedFor {
		if !a.warned["again:"+key] {
			a.warned["again:"+key] = true
			a.log.Warn("sxh-daemon was restarted for this settings change and still differs; not restarting again", "keys", changed)
		}
		return
	}
	if a.failed[key] {
		return
	}
	if a.pending != nil && a.pending.reason == reasonBinary {
		return // the binary's restart reads the settings too
	}
	t := &autoTarget{key: key, reason: reasonSettings, keys: changed}
	if len(changed) == 0 {
		t.reason = reasonProvider
	}
	if a.pending != nil && a.pending.key == key {
		return
	}
	a.log.Info("daemon settings changed; sxh-daemon restarts once no turn runs", "reason", t.reason, "keys", changed)
	a.pending = t
}

// checkBinary looks for a new binary at the daemon's path.
func (a *autoRestarter) checkBinary(ctx context.Context) {
	id, err := a.fileID(a.exe)
	if err != nil || id == a.exeID {
		a.binSeen = ""
		return
	}
	if id != a.binSeen {
		a.binSeen = id // wait until it stays the same for one more check
		return
	}
	key := "binary:" + id
	if key == a.startedFor || a.failed[key] || a.warned[key] || (a.pending != nil && a.pending.key == key) {
		return
	}
	v, err := a.probe(ctx, a.exe)
	if err != nil {
		a.warned[key] = true
		a.log.Warn("sxh-daemon's binary was replaced by one that does not run; not restarting", "binary", a.exe, "err", err)
		return
	}
	if version.Less(v, version.String()) {
		a.warned[key] = true
		a.log.Warn("sxh-daemon's binary was replaced by an older version; not downgrading", "binary", a.exe, "installed", v, "running", version.String())
		return
	}
	a.log.Info("sxh-daemon's binary was replaced; restarting once no turn runs", "binary", a.exe, "installed", v)
	a.pending = &autoTarget{key: key, reason: reasonBinary, version: v}
}

// restartWhenIdle restarts once no turn runs; until then the clients
// are told once that a restart waits.
func (a *autoRestarter) restartWhenIdle(ctx context.Context) {
	t := a.pending
	if !a.idle(ctx) {
		if !t.notified {
			t.notified = true
			a.notify(ctx, a.notice(t, application.RestartPending))
		}
		return
	}
	a.notify(ctx, a.notice(t, application.RestartNow))
	if !a.request(restartRequest{drain: restartDrain, reason: t.reason, target: t.key}) {
		return // a restart is under way already: try again next check
	}
	a.pending, a.inflight = nil, t
}

// restartDrain is the drain of an automatic restart: a turn that starts
// between the idle check and the hand-over gets the usual 30 s.
const restartDrain = 30 * time.Second

// restartFailed is called by the main loop when the hand-over of an
// automatic restart failed: this daemon keeps serving and does not try
// the same change again.
func (a *autoRestarter) restartFailed(ctx context.Context, target string, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	t := a.inflight
	a.inflight = nil
	if target == "" {
		return
	}
	a.failed[target] = true
	if t == nil {
		t = &autoTarget{key: target}
	}
	n := a.notice(t, application.RestartFailed)
	n.Message = "sxh-daemon could not restart (" + err.Error() + ") · run sxh daemon restart to retry"
	a.notify(ctx, n)
}

// notice is the runtime.restarting of a target.
func (a *autoRestarter) notice(t *autoTarget, phase string) application.DaemonRestartNotice {
	n := application.DaemonRestartNotice{Reason: t.reason, Phase: phase, Keys: t.keys, Version: t.version}
	when := "restarting to apply"
	if phase == application.RestartPending {
		when = "restarts when no turn is running"
	}
	switch t.reason {
	case reasonBinary:
		n.Message = fmt.Sprintf("sxh-daemon %s installed · %s", t.version, when)
	case reasonProvider:
		n.Message = "Provider key found · sxh-daemon " + when
	default:
		n.Message = fmt.Sprintf("sxh-daemon settings changed (%s) · %s", strings.Join(t.keys, ", "), when)
	}
	return n
}

// daemonKeyValues reads the daemon-level keys of every settings source
// the daemon reads (user, flag, managed and its drop-ins, a policy
// helper's output): per key, its values in source order, as canonical
// JSON (formatting and key order do not count).
func daemonKeyValues(flag string) (map[string]string, error) {
	srcs, err := config.RuntimeSources(config.ResolvePath(flag))
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, s := range srcs {
		var top map[string]json.RawMessage
		if err := json.Unmarshal(s.Doc, &top); err != nil {
			return nil, fmt.Errorf("%s: %w", s.Path, err)
		}
		for _, k := range daemonLevelKeys {
			raw, ok := top[k]
			if !ok {
				continue
			}
			var v any
			if err := json.Unmarshal(raw, &v); err != nil {
				return nil, fmt.Errorf("%s: %s: %w", s.Path, k, err)
			}
			canon, _ := json.Marshal(v)
			out[k] += s.Label + "\x00" + s.Path + "\x00" + string(canon) + "\n"
		}
	}
	return out, nil
}

// changedKeys lists the keys whose values differ, sorted.
func changedKeys(old, cur map[string]string) []string {
	var out []string
	for _, k := range daemonLevelKeys {
		if old[k] != cur[k] {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

// targetKey identifies the configuration a restart is made for.
func targetKey(keys map[string]string, provider bool) string {
	h := sha256.New()
	for _, k := range daemonLevelKeys {
		fmt.Fprintf(h, "%s=%s\x00", k, keys[k])
	}
	fmt.Fprintf(h, "provider=%t", provider)
	return "settings:" + hex.EncodeToString(h.Sum(nil))[:24]
}

// settingsEnvProviderKey reports ANTHROPIC_API_KEY or
// ANTHROPIC_AUTH_TOKEN in a settings file's env: the next daemon puts
// them in its environment (netx.ApplySettingsEnv) and detects the
// Anthropic provider from them.
func settingsEnvProviderKey() bool {
	env, _ := netx.ReadSettingsEnv(settings.EnvSources(), netx.IsSettingsEnvKey)
	return env.Values[config.EnvAnthropicKey] != "" || env.Values[config.EnvAnthropicAuthToken] != ""
}

// sourcesSignature is the state (size and modification time) of every
// file the daemon reads its own configuration from, and, while no
// provider is configured, of the files whose env may bring a key.
func sourcesSignature(flag string, unconfigured bool) string {
	var b strings.Builder
	add := func(p string) {
		if p == "" {
			return
		}
		st, err := os.Stat(p)
		if err != nil {
			fmt.Fprintf(&b, "%s:-\n", p)
			return
		}
		fmt.Fprintf(&b, "%s:%d:%d\n", p, st.Size(), st.ModTime().UnixNano())
	}
	add(config.UserSettingsPath())
	if f := strings.TrimSpace(config.ResolvePath(flag)); f != "" && !strings.HasPrefix(f, "{") {
		add(f)
	}
	if m := config.ManagedSettingsPath(); m != "" {
		add(m)
		for _, d := range config.ManagedDropIns(m) {
			add(d)
		}
	}
	if unconfigured {
		for _, s := range settings.EnvSources() {
			add(s.Path)
		}
	}
	return b.String()
}
