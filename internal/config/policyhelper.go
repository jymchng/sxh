package config

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Policy helpers (Claude Code's policyHelper and policyHelpers managed
// settings): a program the administrator names in the managed settings
// that computes the managed settings when sxh starts, and again every
// refreshIntervalMs. Built from a best guess (docs/differences-from-cc.md
// "Built from a best guess"): the bundle gives the configuration and its
// rules, not the exchange. The guessed exchange:
//
//   - the helper runs with no arguments, in "/", with the daemon's
//     environment less the variables that change what a program loads
//     (PolicyHelperEnv) and PATH=/usr/bin:/bin:/usr/sbin:/sbin; an
//     inline "script" is given to /bin/sh on its standard input;
//   - it prints one JSON object on stdout, the envelope, whose
//     "managedSettings" object holds the settings (at most
//     PolicyHelperMaxOutput bytes); stderr is only logged;
//   - exit status 0 within timeoutMs (default PolicyHelperTimeout).
//
// Its output replaces the managed tier ("outputBehavior": "replace", the
// default and the only behaviour of the singular policyHelper) or is
// merged over it ("merge"). A failure falls back to the entry's static
// "defaultSettings", the linux entry's on WSL, then the map's "default";
// with none, onFailure decides: "refuse" (the default from a managed
// file) stops sxh-daemon from starting, "continue" starts it on the
// managed files alone. A background refresh that fails keeps the last
// good output.

// Policy helper limits (guesses, see above).
const (
	PolicyHelperTimeout   = 30 * time.Second
	PolicyHelperMaxOutput = 1 << 20
	PolicyHelperPath      = "<policyHelper>"
	policyHelperMaxRetry  = 5
)

// PolicyHelperEntry is one helper configuration: the singular
// policyHelper, or a per-OS entry of policyHelpers.
type PolicyHelperEntry struct {
	Path              string          `json:"path,omitempty"`
	Script            string          `json:"script,omitempty"`
	Interpreter       string          `json:"interpreter,omitempty"`
	TimeoutMs         int64           `json:"timeoutMs,omitempty"`
	RefreshIntervalMs int64           `json:"refreshIntervalMs,omitempty"`
	Retries           int             `json:"retries,omitempty"`
	OnFailure         string          `json:"onFailure,omitempty"`
	OutputBehavior    string          `json:"outputBehavior,omitempty"`
	DefaultSettings   json.RawMessage `json:"defaultSettings,omitempty"`
}

func (e PolicyHelperEntry) hasHelper() bool { return e.Path != "" || e.Script != "" }

// PolicyPlan is what the managed settings ask for: the helper to run
// (nil: none) and the static payload that serves when there is no helper
// or it fails (nil: none).
type PolicyPlan struct {
	Helper *PolicyHelperEntry
	// Key names the helper's configuration in messages: "policyHelper"
	// or "policyHelpers.<os>".
	Key string
	// Payload is the static settings payload, PayloadKey its name.
	Payload    map[string]any
	PayloadKey string
	// Merge: the output (or payload) is merged over the managed files
	// instead of replacing them.
	Merge bool
	// Refuse: a startup failure with no payload stops sxh-daemon.
	Refuse   bool
	Warnings []string
}

// Empty reports whether the plan runs nothing and applies nothing.
func (p PolicyPlan) Empty() bool { return p.Helper == nil && p.Payload == nil }

// PolicyPlatforms is the per-OS chain of this machine: its own key, and
// linux after wsl.
func PolicyPlatforms() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{"macos"}
	case "windows":
		return []string{"windows"}
	case "linux":
		if isWSL() {
			return []string{"wsl", "linux"}
		}
		return []string{"linux"}
	}
	return nil
}

func isWSL() bool {
	if os.Getenv("WSL_DISTRO_NAME") != "" {
		return true
	}
	b, err := os.ReadFile("/proc/sys/kernel/osrelease")
	return err == nil && bytes.Contains(bytes.ToLower(b), []byte("microsoft"))
}

// PlanPolicy reads policyHelper and policyHelpers from the merged
// managed settings (doc) for the platforms chain.
func PlanPolicy(doc map[string]any, platforms []string) PolicyPlan {
	var plan PolicyPlan
	var entries map[string]PolicyHelperEntry
	var deflt map[string]any
	if raw, ok := doc["policyHelpers"]; ok {
		m, ok := raw.(map[string]any)
		if !ok {
			plan.Warnings = append(plan.Warnings, `"policyHelpers" could not be parsed: expected an object mapping OS keys (macos, linux, windows, wsl) to helper entries, plus an optional "default" settings payload`)
		}
		entries = map[string]PolicyHelperEntry{}
		for k, v := range m {
			if k == "default" {
				if obj, ok := v.(map[string]any); ok {
					deflt = withoutHelpers(obj)
				} else {
					plan.Warnings = append(plan.Warnings, `policyHelpers.default is not a settings object; ignored`)
				}
				continue
			}
			e, err := decodeEntry(v)
			if err != nil {
				plan.Warnings = append(plan.Warnings, fmt.Sprintf("policyHelpers.%s: %v; no helper runs from this entry", k, err))
				continue
			}
			entries[k] = e
		}
	}
	// The first helper on the chain wins over policyHelper.
	for _, p := range platforms {
		if e, ok := entries[p]; ok && e.hasHelper() && plan.Helper == nil {
			e := e
			plan.Helper, plan.Key = &e, "policyHelpers."+p
			plan.Merge = e.OutputBehavior == "merge"
			plan.Refuse = e.OnFailure != "continue"
			if e.OnFailure != "" && e.OnFailure != "continue" && e.OnFailure != "refuse" {
				plan.Warnings = append(plan.Warnings, fmt.Sprintf(`"onFailure" on %s is not a recognized value ("continue" or "refuse"); it is treated as "refuse"`, plan.Key))
			}
		}
	}
	// The first payload: the chain's defaultSettings, then "default".
	for _, p := range platforms {
		if e, ok := entries[p]; ok && len(e.DefaultSettings) > 0 && plan.Payload == nil {
			var obj map[string]any
			if json.Unmarshal(e.DefaultSettings, &obj) == nil && obj != nil {
				plan.Payload, plan.PayloadKey = withoutHelpers(obj), "policyHelpers."+p+".defaultSettings"
				if plan.Helper == nil {
					plan.Merge = e.OutputBehavior == "merge"
				}
			} else {
				plan.Warnings = append(plan.Warnings, fmt.Sprintf(`"policyHelpers.%s.defaultSettings" is not a valid static settings payload; ignored`, p))
			}
		}
	}
	if plan.Payload == nil && deflt != nil {
		plan.Payload, plan.PayloadKey = deflt, "policyHelpers.default"
	}
	if plan.Helper != nil || plan.Payload != nil {
		return plan
	}
	// With no helper and no payload on the map: the singular key.
	if raw, ok := doc["policyHelper"]; ok {
		e, err := decodeEntry(raw)
		switch {
		case err != nil:
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("policyHelper: %v; no helper runs", err))
		case e.Script != "":
			plan.Warnings = append(plan.Warnings, "inline scripts are not supported on the singular policyHelper key")
		case e.Path != "":
			for _, f := range []struct {
				set  bool
				name string
			}{{e.OutputBehavior != "", "outputBehavior"}, {e.Retries != 0, "retries"}, {e.OnFailure != "", "onFailure"}, {len(e.DefaultSettings) > 0, "defaultSettings"}} {
				if f.set {
					plan.Warnings = append(plan.Warnings, fmt.Sprintf(`"%s" on the singular policyHelper is ignored — it is only honored on the policyHelpers per-OS entries`, f.name))
				}
			}
			e.Retries, e.OutputBehavior, e.OnFailure, e.DefaultSettings = 0, "replace", "refuse", nil
			plan.Helper, plan.Key, plan.Refuse = &e, "policyHelper", true
		}
	}
	return plan
}

func decodeEntry(v any) (PolicyHelperEntry, error) {
	var e PolicyHelperEntry
	raw, err := json.Marshal(v)
	if err != nil {
		return e, err
	}
	if err := json.Unmarshal(raw, &e); err != nil {
		return e, errors.New("not a helper entry object")
	}
	if e.Path != "" && !filepath.IsAbs(e.Path) {
		return PolicyHelperEntry{}, errors.New("path must be absolute")
	}
	if e.Path != "" && filepath.Clean(e.Path) != e.Path {
		return PolicyHelperEntry{}, errors.New(`path must be in normalized form (no "." or ".." segments, no doubled or trailing separators)`)
	}
	if e.Script != "" {
		if e.Interpreter != "" && e.Interpreter != "sh" {
			return PolicyHelperEntry{}, errors.New("interpreter must be 'sh' on macos/linux/wsl")
		}
		if len(e.Script) > 65536 {
			return PolicyHelperEntry{}, errors.New("script must be at most 65536 characters")
		}
		if strings.ContainsRune(e.Script, 0) {
			return PolicyHelperEntry{}, errors.New("script must not contain NUL bytes")
		}
	}
	if e.TimeoutMs != 0 && e.TimeoutMs < 1000 {
		return PolicyHelperEntry{}, errors.New("timeoutMs must be at least 1000")
	}
	if e.Retries < 0 {
		e.Retries = 0
	}
	if e.Retries > policyHelperMaxRetry {
		e.Retries = policyHelperMaxRetry
	}
	switch e.OutputBehavior {
	case "", "replace", "merge":
	default:
		return PolicyHelperEntry{}, fmt.Errorf("%q is unrecognized as outputBehavior", e.OutputBehavior)
	}
	return e, nil
}

// withoutHelpers drops policyHelper and policyHelpers from a payload or
// an output: they cannot configure further policy helpers.
func withoutHelpers(m map[string]any) map[string]any {
	if _, a := m["policyHelper"]; !a {
		if _, b := m["policyHelpers"]; !b {
			return m
		}
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		if k != "policyHelper" && k != "policyHelpers" {
			out[k] = v
		}
	}
	return out
}

// PolicyHelperEnv is the helper's environment: environ less the
// variables that change what a program or a shell loads, with a fixed
// PATH.
func PolicyHelperEnv(environ []string) []string {
	out := make([]string, 0, len(environ)+1)
	for _, kv := range environ {
		k, _, _ := strings.Cut(kv, "=")
		switch {
		case k == "PATH", k == "CDPATH", k == "PYTHONPATH", k == "PYTHONHOME", k == "NODE_PATH", k == "NODE_OPTIONS",
			k == "RUBYLIB", k == "RUBYOPT", k == "PERL5LIB", k == "PERLLIB", k == "PERL5OPT", k == "GEM_PATH", k == "GEM_HOME",
			k == "CLASSPATH", k == "BASH_ENV", k == "ENV", k == "SHELLOPTS", k == "BASHOPTS", k == "BASH_XTRACEFD",
			k == "POSIXLY_CORRECT", k == "TMOUT", k == "IFS", k == "PS4",
			strings.HasPrefix(k, "LD_"), strings.HasPrefix(k, "DYLD_"), strings.HasPrefix(k, "BASH_FUNC_"):
			continue
		}
		out = append(out, kv)
	}
	return append(out, "PATH=/usr/bin:/bin:/usr/sbin:/sbin")
}

// PolicyHelperError is a failed run.
type PolicyHelperError struct {
	Key    string
	Reason string
	// Final: output was produced and refused (not retried).
	Final bool
}

func (e *PolicyHelperError) Error() string { return e.Key + ": " + e.Reason }

// RunPolicyHelper runs a helper once and returns its managedSettings.
func RunPolicyHelper(ctx context.Context, key string, e PolicyHelperEntry) (map[string]any, error) {
	timeout := PolicyHelperTimeout
	if e.TimeoutMs > 0 {
		timeout = time.Duration(e.TimeoutMs) * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var cmd *exec.Cmd
	if e.Script != "" {
		cmd = exec.CommandContext(ctx, "/bin/sh", "-s")
		cmd.Stdin = strings.NewReader(e.Script)
	} else {
		if st, err := os.Stat(e.Path); err != nil {
			return nil, &PolicyHelperError{Key: key, Reason: "cannot stat path: " + err.Error(), Final: true}
		} else if !st.Mode().IsRegular() {
			return nil, &PolicyHelperError{Key: key, Reason: "path is not a regular file: " + e.Path, Final: true}
		}
		cmd = exec.CommandContext(ctx, e.Path)
	}
	cmd.Dir = "/"
	cmd.Env = PolicyHelperEnv(os.Environ())
	stdout := &limitedBuffer{max: PolicyHelperMaxOutput}
	stderr := &limitedBuffer{max: 64 << 10}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.WaitDelay = 2 * time.Second
	err := cmd.Run()
	name := e.Path
	if name == "" {
		name = "/bin/sh (inline script)"
	}
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		return nil, &PolicyHelperError{Key: key, Reason: fmt.Sprintf("`%s` timed out after %d ms", name, timeout.Milliseconds())}
	case stdout.over:
		return nil, &PolicyHelperError{Key: key, Reason: fmt.Sprintf("policyHelper stdout: subprocess stdout exceeded %d bytes", PolicyHelperMaxOutput), Final: true}
	case err != nil:
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			reason := fmt.Sprintf("`%s` exited with code %d", name, ee.ExitCode())
			if line, _, _ := strings.Cut(strings.TrimSpace(stderr.buf.String()), "\n"); line != "" {
				reason += "; policyHelper stderr: " + line
			}
			return nil, &PolicyHelperError{Key: key, Reason: reason}
		}
		return nil, &PolicyHelperError{Key: key, Reason: fmt.Sprintf("`%s` could not be run: %v", name, err)}
	}
	var env map[string]json.RawMessage
	if json.Unmarshal(bytes.TrimSpace(stdout.buf.Bytes()), &env) != nil || env == nil {
		return nil, &PolicyHelperError{Key: key, Reason: "invalid envelope: stdout is not a JSON object", Final: true}
	}
	var ms map[string]any
	if raw, ok := env["managedSettings"]; !ok || json.Unmarshal(raw, &ms) != nil || ms == nil {
		return nil, &PolicyHelperError{Key: key, Reason: `invalid envelope: no "managedSettings" object`, Final: true}
	}
	return withoutHelpers(ms), nil
}

type limitedBuffer struct {
	buf  bytes.Buffer
	max  int
	over bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > b.max {
		b.over = true
		b.buf.Write(p[:max(0, b.max-b.buf.Len())])
		return len(p), nil
	}
	return b.buf.Write(p)
}

// runWithRetries runs the helper up to Retries+1 times, with a short
// randomized backoff (250 ms doubling, at most 4 s) between attempts.
func runWithRetries(ctx context.Context, key string, e PolicyHelperEntry) (map[string]any, error) {
	delay := 250 * time.Millisecond
	var last error
	for attempt := 0; attempt <= e.Retries; attempt++ {
		if attempt > 0 {
			d := delay/2 + time.Duration(rand.Int64N(int64(delay/2)+1))
			select {
			case <-ctx.Done():
				return nil, last
			case <-time.After(d):
			}
			delay = min(2*delay, 4*time.Second)
		}
		out, err := RunPolicyHelper(ctx, key, e)
		if err == nil {
			return out, nil
		}
		last = err
		var pe *PolicyHelperError
		if errors.As(err, &pe) && pe.Final {
			break
		}
	}
	return nil, last
}

// PolicyResult is the managed tier a plan produced.
type PolicyResult struct {
	// Settings replace the managed files (Merge false) or merge over
	// them (Merge true); nil: the managed files alone.
	Settings map[string]any
	Merge    bool
	// From names what Settings come from: PolicyHelperPath or a payload
	// key.
	From string
	// Notice describes a failure that was survived ("" = none).
	Notice string
	// Refused: sxh-daemon must not start; Notice says why.
	Refused bool
	// Generation changes whenever Settings change.
	Generation uint64
}

// policyRunner keeps the result of the plan of the current managed
// settings, process-wide, and refreshes it in the background.
type policyRunner struct {
	mu     sync.Mutex
	key    string
	res    PolicyResult
	gen    uint64
	cancel context.CancelFunc
}

var policy = &policyRunner{}

// ManagedPolicy returns the managed tier the policy helpers of doc (the
// merged managed settings) produce. The helper runs once per
// configuration and process; a refreshIntervalMs re-runs it in the
// background.
func ManagedPolicy(doc map[string]any) PolicyResult {
	plan := PlanPolicy(doc, PolicyPlatforms())
	return policy.result(plan)
}

func planKey(plan PolicyPlan) string {
	raw, _ := json.Marshal(struct {
		H *PolicyHelperEntry
		K string
		P map[string]any
		M bool
		R bool
	}{plan.Helper, plan.Key, plan.Payload, plan.Merge, plan.Refuse})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (r *policyRunner) result(plan PolicyPlan) PolicyResult {
	if plan.Empty() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.stopLocked()
		r.key, r.res = "", PolicyResult{}
		return PolicyResult{}
	}
	key := planKey(plan)
	r.mu.Lock()
	defer r.mu.Unlock()
	if key == r.key {
		return r.res
	}
	r.stopLocked()
	r.key = key
	r.gen++
	res := PolicyResult{Merge: plan.Merge, Generation: r.gen}
	if plan.Helper == nil {
		res.Settings, res.From = plan.Payload, plan.PayloadKey
		r.res = res
		return res
	}
	out, err := runWithRetries(context.Background(), plan.Key, *plan.Helper)
	switch {
	case err == nil:
		res.Settings, res.From = out, PolicyHelperPath
	case plan.Payload != nil:
		res.Settings, res.From = plan.Payload, plan.PayloadKey
		res.Notice = fmt.Sprintf("policyHelper failed: %v; the static settings payload %s applies in its place", err, plan.PayloadKey)
	case plan.Refuse:
		res.Refused = true
		res.Notice = fmt.Sprintf("sxh cannot start: the managed settings require the policy helper %s to succeed (onFailure \"refuse\"), and it failed: %v", plan.Key, err)
	default:
		res.Notice = fmt.Sprintf("policyHelpers entry skipped (onFailure \"continue\"): %v; sxh started without the helper's output", err)
	}
	r.res = res
	if every := plan.Helper.RefreshIntervalMs; every > 0 && !res.Refused {
		ctx, cancel := context.WithCancel(context.Background())
		r.cancel = cancel
		go r.refresh(ctx, key, plan, time.Duration(every)*time.Millisecond)
	}
	return res
}

func (r *policyRunner) stopLocked() {
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
}

// refresh re-runs the helper every interval. A failed refresh keeps the
// last good output (or the payload in force).
func (r *policyRunner) refresh(ctx context.Context, key string, plan PolicyPlan, every time.Duration) {
	t := time.NewTicker(max(every, time.Second))
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		out, err := runWithRetries(ctx, plan.Key, *plan.Helper)
		r.mu.Lock()
		if r.key != key || ctx.Err() != nil {
			r.mu.Unlock()
			return
		}
		if err != nil {
			if r.res.From == PolicyHelperPath {
				r.res.Notice = fmt.Sprintf("policyHelper refresh failed (retaining current policy): %v", err)
			} else {
				r.res.Notice = fmt.Sprintf("policyHelper refresh: helper still failing (%v)", err)
			}
		} else if r.res.From != PolicyHelperPath || !jsonEqual(r.res.Settings, out) {
			r.gen++
			r.res = PolicyResult{Settings: out, Merge: plan.Merge, From: PolicyHelperPath, Generation: r.gen}
		} else {
			r.res.Notice = ""
		}
		r.mu.Unlock()
	}
}

// PolicyGeneration is the generation of the current result (0: none);
// the settings store compares it to notice a refresh.
func PolicyGeneration() uint64 {
	policy.mu.Lock()
	defer policy.mu.Unlock()
	if policy.key == "" {
		return 0
	}
	return policy.res.Generation
}

// CurrentPolicy is the current result without planning again.
func CurrentPolicy() PolicyResult {
	policy.mu.Lock()
	defer policy.mu.Unlock()
	return policy.res
}

// ResetPolicyForTest forgets the current result and stops refreshing.
func ResetPolicyForTest() {
	policy.mu.Lock()
	defer policy.mu.Unlock()
	policy.stopLocked()
	policy.key, policy.res = "", PolicyResult{}
}

func jsonEqual(a, b map[string]any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}
