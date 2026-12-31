package parity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sxh-io/sxh/tests/parity/stub"
)

// The programs compared.
const (
	ClaudeCode = "claude-code"
	Sxh        = "sxh"
)

// DummyKey is the API key both programs are given. It is not a real
// key; the stub masks it in every record anyway.
const DummyKey = "sk-ant-api03-parity-dummy-key-0000000000000000000000000000000000000000-AAAAAAAA"

// Program is one of the two programs under comparison.
type Program struct {
	Name string // ClaudeCode or Sxh
	// Bin is the claude binary, or the sxh binary (sxh-daemon must sit
	// in the same directory).
	Bin string
}

// Result is what one run produced.
type Result struct {
	Program  string            `json:"program"`
	Run      string            `json:"run"`
	ExitCode int               `json:"exit_code"`
	Stdout   string            `json:"stdout"`
	Stderr   string            `json:"stderr"`
	Records  []stub.Record     `json:"records"`
	Screens  map[string]string `json:"screens,omitempty"`
	// Before holds the exit codes of the earlier steps.
	Before   []int  `json:"before,omitempty"`
	Error    string `json:"error,omitempty"`
	Duration string `json:"duration"`
	// Paths that normalization replaces.
	Workspace string `json:"workspace"`
	Home      string `json:"home"`
}

// Exec runs r with program p in a fresh directory under dir and
// returns what it produced. The stub runs in this process.
func Exec(ctx context.Context, p Program, r Run, dir string) (*Result, error) {
	start := time.Now()
	if err := os.RemoveAll(dir); err != nil {
		return nil, err
	}
	home := filepath.Join(dir, "home")
	ws := filepath.Join(dir, "ws")
	for _, d := range []string{home, ws} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	// Sockets need short paths.
	short, err := os.MkdirTemp("/tmp", "px")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(short)

	// In sorted order: some file systems list a folder in the order its
	// entries were made (tmpfs: newest first), and both programs read
	// rules folders in the folder's own order. A map's order would make
	// two runs of one scenario differ.
	names := make([]string, 0, len(r.Files))
	for name := range r.Files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		content := r.Files[name]
		path := filepath.Join(ws, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(path, []byte(expand(content, ws)), 0o600); err != nil {
			return nil, err
		}
	}
	if err := seedConfig(p, r, home); err != nil {
		return nil, err
	}

	script, err := r.ScriptFor(ws)
	if err != nil {
		return nil, err
	}
	logf, err := os.Create(filepath.Join(dir, "requests.jsonl"))
	if err != nil {
		return nil, err
	}
	defer logf.Close()
	s := stub.New(script, stub.Options{Log: logf, Secrets: []string{DummyKey}})
	caPath := ""
	if r.Network == NetProxy {
		ca, err := stub.NewCA()
		if err != nil {
			return nil, err
		}
		caPath = filepath.Join(dir, "ca.pem")
		if err := ca.WritePEM(caPath); err != nil {
			return nil, err
		}
		s.EnableProxy(ca)
	}
	if err := s.Start("127.0.0.1:0"); err != nil {
		return nil, err
	}
	defer s.Close()

	env := Env(p, r, home, short, s.URL(), caPath)
	res := &Result{Program: p.Name, Run: r.ID(), Workspace: ws, Home: home}
	socket := filepath.Join(short, "d.sock")
	defer stopDaemon(socket)

	for _, st := range r.Before {
		args := append(p.baseArgs(socket), append([]string{"-p", st.Prompt}, st.Args...)...)
		code, _, _, err := runCmd(ctx, p.Bin, args, env, ws, time.Duration(r.Timeout)*time.Second)
		if err != nil {
			return nil, err
		}
		res.Before = append(res.Before, code)
	}

	if r.Mode == ModeTUI {
		res.Screens, err = runTUI(ctx, p, r, env, ws, short, socket)
		if err != nil {
			res.Error = err.Error()
		}
	} else if r.Mode == ModeSDK {
		args := append(p.baseArgs(socket), "-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose")
		args = append(args, r.Args...)
		args = append(args, p.ownArgs(r)...)
		code, stdout, stderr, err := runSDK(ctx, p.Bin, args, env, ws, r.SDK, s.Served, time.Duration(r.Timeout)*time.Second)
		if err != nil {
			res.Error = err.Error()
		}
		res.ExitCode, res.Stdout, res.Stderr = code, stdout, stderr
	} else {
		args := p.baseArgs(socket)
		args = append(args, "-p", r.Prompt, "--output-format", r.Mode)
		if r.Mode == ModeStreamJSON {
			args = append(args, "--verbose")
		}
		args = append(args, r.Args...)
		args = append(args, p.ownArgs(r)...)
		code, stdout, stderr, err := runCmd(ctx, p.Bin, args, env, ws, time.Duration(r.Timeout)*time.Second)
		if err != nil {
			res.Error = err.Error()
		}
		res.ExitCode, res.Stdout, res.Stderr = code, stdout, stderr
	}
	// Late requests (a title, a summary) are given a moment.
	time.Sleep(300 * time.Millisecond)
	res.Records = s.Records()
	res.Duration = time.Since(start).Round(time.Millisecond).String()
	if b, err := json.MarshalIndent(res, "", " "); err == nil {
		_ = os.WriteFile(filepath.Join(dir, "result.json"), b, 0o600)
	}
	return res, nil
}

func (p Program) baseArgs(socket string) []string {
	if p.Name == Sxh {
		return []string{"--socket", socket}
	}
	return nil
}

func (p Program) ownArgs(r Run) []string {
	if p.Name == Sxh {
		return r.SxhArgs
	}
	return r.CCArgs
}

// runZone is the time zone of a run that starts at now: UTC, or six
// hours behind it for a run that midnight could fall into. A program
// tells its model when the date changes under a session, which the
// recorded run does not have (ci of 2026-12-29: permtool.text at
// midnight UTC).
func runZone(now time.Time) string {
	if u := now.UTC(); u.Add(15*time.Minute).Day() != u.Day() {
		return "Etc/GMT+6"
	}
	return "UTC"
}

// Env is the complete environment of a program run: nothing of the
// caller's environment is passed on.
func Env(p Program, r Run, home, short, stubURL, caPath string) []string {
	m := map[string]string{
		"HOME":    home,
		"PATH":    runPath(),
		"TERM":    "xterm-256color",
		"LANG":    "C.UTF-8",
		"SHELL":   "/bin/bash",
		"USER":    "parity",
		"LOGNAME": "parity",
		"TZ":      runZone(time.Now()),
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
		"ANTHROPIC_API_KEY":                        DummyKey,
	}
	switch r.Network {
	case NetProxy:
		for _, k := range []string{"HTTPS_PROXY", "HTTP_PROXY", "https_proxy", "http_proxy"} {
			m[k] = stubURL
		}
		m["NODE_EXTRA_CA_CERTS"] = caPath
		m["SSL_CERT_FILE"] = caPath
	default:
		m["ANTHROPIC_BASE_URL"] = stubURL
		for _, k := range []string{"HTTPS_PROXY", "HTTP_PROXY", "https_proxy", "http_proxy"} {
			m[k] = "http://127.0.0.1:9" // nothing listens: other hosts fail
		}
		m["NO_PROXY"] = "127.0.0.1,localhost"
		m["no_proxy"] = "127.0.0.1,localhost"
	}
	// PARITY_EXTRA_PATH: directories put first on PATH for both programs,
	// for tools that are not in the system directories (the sandbox
	// scenario needs socat for Claude Code).
	if extra := os.Getenv("PARITY_EXTRA_PATH"); extra != "" {
		m["PATH"] = extra + ":" + m["PATH"]
	}
	if p.Name == ClaudeCode {
		m["CLAUDE_CONFIG_DIR"] = filepath.Join(home, ".claude")
	} else {
		m["PATH"] = filepath.Dir(p.Bin) + ":" + m["PATH"]
		m["XDG_RUNTIME_DIR"] = short
	}
	for k, v := range r.Env {
		if v == "" {
			delete(m, k)
			continue
		}
		m[k] = v
	}
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

// seedConfig writes the settings both programs read, and the state
// that skips their first-run screens (onboarding, the folder trust
// question, Claude Code's question about the API key).
func seedConfig(p Program, r Run, home string) error {
	settings := map[string]any{}
	for k, v := range r.Settings {
		settings[k] = v
	}
	// The folder is not trusted in advance: sxh keeps its trust
	// decisions in its database, so interactive runs answer both
	// programs' trust dialog the same way.
	state := map[string]any{
		"hasCompletedOnboarding": true,
		"lastOnboardingVersion":  "2.1.341",
		"theme":                  "dark",
		"numStartups":            5,
	}
	var dir, stateFile string
	if p.Name == ClaudeCode {
		dir = filepath.Join(home, ".claude")
		stateFile = filepath.Join(dir, ".claude.json")
		// Claude Code asks once whether to use an ANTHROPIC_API_KEY;
		// the answer is kept by the key's last 20 characters.
		state["customApiKeyResponses"] = map[string]any{"approved": []string{DummyKey[len(DummyKey)-20:]}, "rejected": []string{}}
	} else {
		dir = filepath.Join(home, ".sxh")
		stateFile = filepath.Join(home, ".sxh.json")
		settings["theme"] = "dark"
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(settings, "", " ")
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), b, 0o600); err != nil {
		return err
	}
	b, _ = json.MarshalIndent(state, "", " ")
	return os.WriteFile(stateFile, b, 0o600)
}

// runCmd runs a program to its end (or its timeout).
func runCmd(ctx context.Context, bin string, args, env []string, dir string, timeout time.Duration) (int, string, string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = env
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		code = ee.ExitCode()
		err = nil
	case err != nil:
		return -1, stdout.String(), stderr.String(), err
	}
	if ctx.Err() != nil {
		return -1, stdout.String(), stderr.String(), fmt.Errorf("timed out after %s", timeout)
	}
	return code, stdout.String(), stderr.String(), nil
}

// stopDaemon stops the sxh-daemon a run started (its pid is written
// beside the socket).
func stopDaemon(socket string) {
	b, err := os.ReadFile(socket + ".pid")
	if err != nil {
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 1 {
		return
	}
	_ = syscall.Kill(pid, syscall.SIGTERM)
	for i := 0; i < 50; i++ {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
}

// runTUI drives the interactive program in a private tmux server.
func runTUI(ctx context.Context, p Program, r Run, env []string, ws, short, socket string) (map[string]string, error) {
	if _, err := exec.LookPath("tmux"); err != nil {
		return nil, errors.New("tmux is not installed")
	}
	tsock := filepath.Join(short, "t")
	conf := filepath.Join(short, "tmux.conf")
	if err := os.WriteFile(conf, []byte("set -g remain-on-exit on\nset -g status off\nset -g history-limit 5000\n"), 0o600); err != nil {
		return nil, err
	}
	tmux := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "tmux", append([]string{"-S", tsock, "-f", conf}, args...)...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "TERM=xterm-256color", "HOME=" + short, "LANG=C.UTF-8"}
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	argv := append([]string{"/usr/bin/env", "-i"}, env...)
	argv = append(argv, p.Bin)
	argv = append(argv, p.baseArgs(socket)...)
	argv = append(argv, r.Args...)
	argv = append(argv, p.ownArgs(r)...)
	shell := "cd " + shq(ws) + " && exec"
	for _, a := range argv {
		shell += " " + shq(a)
	}
	if out, err := tmux("new-session", "-d", "-s", "p", "-x", "120", "-y", "40", shell); err != nil {
		return nil, fmt.Errorf("tmux new-session: %v: %s", err, out)
	}
	defer func() { _, _ = tmux("kill-server") }()
	capture := func() string {
		out, _ := tmux("capture-pane", "-p", "-t", "p")
		return out
	}
	screens := map[string]string{}
	settle := func(ms, timeout int) {
		deadline := time.Now().Add(time.Duration(timeout) * time.Second)
		last, since := capture(), time.Now()
		for time.Now().Before(deadline) {
			time.Sleep(200 * time.Millisecond)
			cur := capture()
			if cur != last {
				last, since = cur, time.Now()
				continue
			}
			if time.Since(since) >= time.Duration(ms)*time.Millisecond {
				return
			}
		}
	}
	marked := time.Now()
	for _, st := range expandSteps(r.TUI) {
		if st.mark {
			marked = time.Now()
		}
		timeout := st.Timeout
		if timeout == 0 {
			timeout = 30
		}
		switch {
		case st.Type != "":
			_, _ = tmux("send-keys", "-t", "p", "-l", strings.ReplaceAll(st.Type, "{{prompt}}", r.Prompt))
			time.Sleep(300 * time.Millisecond)
		case st.Key != "":
			_, _ = tmux("send-keys", "-t", "p", st.Key)
			time.Sleep(300 * time.Millisecond)
		case st.Wait != "":
			re, err := regexp.Compile(st.Wait)
			if err != nil {
				return screens, err
			}
			deadline := time.Now().Add(time.Duration(timeout) * time.Second)
			for time.Now().Before(deadline) && !re.MatchString(capture()) {
				time.Sleep(250 * time.Millisecond)
			}
		case st.Settle > 0:
			settle(st.Settle, timeout)
		case st.Since > 0:
			time.Sleep(time.Until(marked.Add(time.Duration(st.Since) * time.Second)))
		case st.Size != "":
			cols, rows, _ := strings.Cut(st.Size, "x")
			if out, err := tmux("resize-window", "-t", "p", "-x", cols, "-y", rows); err != nil {
				return screens, fmt.Errorf("tmux resize-window %s: %v: %s", st.Size, err, out)
			}
		case st.Capture != "" && st.Colours:
			screens[st.Capture], _ = tmux("capture-pane", "-p", "-e", "-t", "p")
		case st.Capture != "":
			screens[st.Capture] = capture()
		}
	}
	return screens, nil
}

func shq(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// runPath is the PATH of a run: the system's, after PARITY_PATH (a
// directory with a tool the machine lacks there, such as socat for the
// sandbox runs).
func runPath() string {
	if p := os.Getenv("PARITY_PATH"); p != "" {
		return p + ":/usr/local/bin:/usr/bin:/bin"
	}
	return "/usr/local/bin:/usr/bin:/bin"
}
