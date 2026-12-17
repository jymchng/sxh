package nouns

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/execution"
	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
	"github.com/sxh-io/sxh/internal/plugins"
	"github.com/sxh-io/sxh/internal/version"
)

// $.process: commands on the host by argument vector, no shell, with the
// person's own access (no permission prompt).
func init() {
	host.RegisterNoun(host.NounFunc{N: "process", M: []host.Method{
		{Name: "run", Event: host.EventSame, Input: runInput, Call: processRun},
		{Name: "spawn", Kind: host.StreamMethod, Stream: processSpawn, Wrap: streamWrap},
		{Name: "hookEnv", Event: host.EventSame, Input: noArgs, Call: hookEnv},
		{Name: "open", Event: host.EventSame, Input: openInput, Call: childOpen},
		{Name: "send", Event: host.EventSame, Input: childInput("send"), Call: childSend},
		{Name: "end", Event: host.EventSame, Input: childInput("end"), Call: childEnd},
		{Name: "read", Event: host.EventSame, Input: childInput("read"), Call: childRead},
		{Name: "signal", Event: host.EventSame, Input: childInput("signal"), Call: childSignal},
		{Name: "close", Event: host.EventSame, Input: childInput("close"), Call: childClose},
	}})
	host.RegisterEvent(host.EventSpec{Name: "process.spawn", Kind: host.OpEvent, Streaming: true, Pinned: []string{"child"}})
}

// Process bounds.
const (
	processDefaultTimeout = 30 * time.Second
	processMaxTimeout     = 10 * time.Minute
)

func argvOf(v host.Value) ([]string, error) {
	list, ok := v.([]any)
	if !ok || len(list) == 0 {
		return nil, errors.New("takes an argument vector: argv[0] the executable")
	}
	out := make([]string, len(list))
	for i, a := range list {
		s, ok := a.(string)
		if !ok {
			return nil, errors.New("argv holds strings only")
		}
		out[i] = s
	}
	return out, nil
}

func runInput(c *host.Call) (host.Value, error) {
	if _, err := argvOf(c.Arg(0)); err != nil {
		return nil, err
	}
	e := jsrt.NewObject("argv", c.Arg(0))
	if init, ok := c.Arg(1).(*jsrt.Object); ok {
		e.Set("init", init)
	}
	return e, nil
}

// command builds the child: argv, cwd (the session's by default), the
// daemon's environment with env laid over it, Git with repository hooks
// off.
func command(ctx context.Context, c *host.Call, argv []string, cwd string, env host.Value) *exec.Cmd {
	if argv[0] == "git" {
		argv = append([]string{"git", "-c", "core.hooksPath=" + os.DevNull}, argv[1:]...)
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = cwdOf(c)
	if cwd != "" {
		cmd.Dir = resolve(c, cwd)
	}
	cmd.Env = os.Environ()
	if o, ok := env.(*jsrt.Object); ok {
		for _, k := range o.Keys {
			if v, ok := o.Values[k].(string); ok {
				cmd.Env = append(cmd.Env, k+"="+v)
			}
		}
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

func startFailed(member string, argv []string, err error) error {
	return &host.Failed{Text: fmt.Sprintf("$.process.%s(%s) failed: %s", member, argv[0], errCode(err))}
}

// capped keeps the first 4 MiB written to it.
type capped struct {
	buf bytes.Buffer
	cut bool
}

func (w *capped) Write(p []byte) (int, error) {
	if room := ByteLimit - w.buf.Len(); room < len(p) {
		w.cut = true
		if room > 0 {
			w.buf.Write(p[:room])
		}
		return len(p), nil
	}
	return w.buf.Write(p)
}

func exitCodeOf(st *os.ProcessState) float64 {
	if st == nil {
		return -1
	}
	if ws, ok := st.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return float64(128 + int(ws.Signal()))
	}
	return float64(st.ExitCode())
}

func processRun(c *host.Call) (host.Value, error) {
	argv, err := argvOf(fieldOf(c.Input, "argv"))
	if err != nil {
		return nil, err
	}
	init, _ := jsrt.Field(c.Input, "init")
	timeout := processDefaultTimeout
	if t, ok := jsrt.Field(init, "timeoutMs"); ok {
		if f, ok := t.(float64); ok && f > 0 {
			timeout = time.Duration(f) * time.Millisecond
			if timeout > processMaxTimeout {
				timeout = processMaxTimeout
			}
		}
	}
	ctx, cancel := context.WithTimeout(c.Ctx, timeout)
	defer cancel()
	env, _ := jsrt.Field(init, "env")
	cmd := command(ctx, c, argv, jsrt.StringField(init, "cwd"), env)
	if s, ok := jsrt.Field(init, "stdin"); ok {
		if str, ok := s.(string); ok {
			cmd.Stdin = strings.NewReader(str)
		}
	}
	var out, errw capped
	cmd.Stdout, cmd.Stderr = &out, &errw
	if err := cmd.Start(); err != nil {
		return nil, startFailed("run", argv, err)
	}
	err = cmd.Wait()
	if ctx.Err() == context.DeadlineExceeded {
		return nil, &host.Failed{Text: fmt.Sprintf("$.process.run(%s) failed: ETIMEDOUT: still running after %d ms", argv[0], timeout.Milliseconds())}
	}
	if err != nil && cmd.ProcessState == nil {
		return nil, startFailed("run", argv, err)
	}
	return jsrt.NewObject("exitCode", exitCodeOf(cmd.ProcessState), "stdout", toText(out.buf.Bytes()), "stderr", toText(errw.buf.Bytes()),
		"isStdoutTruncated", out.cut, "isStderrTruncated", errw.cut), nil
}

// --- spawn: a streaming event ------------------------------------------------

func spawnInput(c *host.Call) (*jsrt.Object, []string, error) {
	req, ok := c.Arg(0).(*jsrt.Object)
	if !ok {
		return nil, nil, errors.New("takes { argv, cwd, env, input }")
	}
	argv, err := argvOf(fieldOf(req, "argv"))
	if err != nil {
		return nil, nil, err
	}
	return req.Clone(), argv, nil
}

// child is a started process whose output comes as pieces.
type child struct {
	cmd    *exec.Cmd
	group  execution.Group // checked against a reused id (D348-37)
	stdin  io.WriteCloser
	pieces chan host.Value
	done   chan struct{}
	waitMu sync.Mutex
	result host.Value
	err    error
	stop   context.CancelFunc
}

// startChild starts argv and pumps both pipes into pieces.
func startChild(c *host.Call, member string, e host.Value, input *string, keepInput bool) (*child, error) {
	argv, err := argvOf(fieldOf(e, "argv"))
	if err != nil {
		return nil, err
	}
	ctx, stop := context.WithCancel(c.Ctx)
	env, _ := jsrt.Field(e, "env")
	cmd := command(ctx, c, argv, jsrt.StringField(e, "cwd"), env)
	ch := &child{cmd: cmd, pieces: make(chan host.Value, 16), done: make(chan struct{}), stop: stop}
	if keepInput {
		w, err := cmd.StdinPipe()
		if err != nil {
			stop()
			return nil, err
		}
		ch.stdin = w
	} else if input != nil {
		cmd.Stdin = strings.NewReader(*input)
	}
	so, err := cmd.StdoutPipe()
	if err != nil {
		stop()
		return nil, err
	}
	se, err := cmd.StderrPipe()
	if err != nil {
		stop()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		stop()
		return nil, startFailed(member, argv, err)
	}
	ch.group = execution.GroupOf(cmd.Process.Pid)
	var wg sync.WaitGroup
	pump := func(name string, r io.Reader) {
		defer wg.Done()
		buf := make([]byte, 32<<10)
		for {
			n, err := r.Read(buf)
			if n > 0 {
				b := append([]byte(nil), buf[:n]...)
				p := jsrt.NewObject("stream", name, "text", toText(b))
				if !utf8.Valid(b) {
					p.Set("base64", base64.StdEncoding.EncodeToString(b))
				}
				select {
				case ch.pieces <- p:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				return
			}
		}
	}
	wg.Add(2)
	go pump("stdout", so)
	go pump("stderr", se)
	go func() {
		wg.Wait()
		err := cmd.Wait()
		code, sig := any(nil), any(nil)
		if st := cmd.ProcessState; st != nil {
			if ws, ok := st.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
				sig = signalName(ws.Signal())
			} else {
				code = float64(st.ExitCode())
			}
		} else if err != nil {
			ch.err = err
		}
		ch.result = jsrt.NewObject("code", code, "signal", sig)
		close(ch.pieces)
		close(ch.done)
		stop()
	}()
	return ch, nil
}

func (ch *child) kill() {
	if ch.cmd.Process != nil {
		_ = ch.group.Signal(syscall.SIGKILL)
	}
	ch.stop()
}

var signalNames = map[syscall.Signal]string{
	syscall.SIGTERM: "SIGTERM", syscall.SIGKILL: "SIGKILL", syscall.SIGINT: "SIGINT", syscall.SIGHUP: "SIGHUP",
	syscall.SIGQUIT: "SIGQUIT", syscall.SIGUSR1: "SIGUSR1", syscall.SIGUSR2: "SIGUSR2", syscall.SIGSTOP: "SIGSTOP",
	syscall.SIGCONT: "SIGCONT", syscall.SIGWINCH: "SIGWINCH", syscall.SIGPIPE: "SIGPIPE", syscall.SIGABRT: "SIGABRT",
	syscall.SIGSEGV: "SIGSEGV",
}

func signalName(s syscall.Signal) string {
	if n, ok := signalNames[s]; ok {
		return n
	}
	return "SIG" + strconv.Itoa(int(s))
}

func signalOf(name string) (syscall.Signal, bool) {
	for s, n := range signalNames {
		if n == name {
			return s, true
		}
	}
	return 0, false
}

// processSpawn is $.process.spawn: the streaming event process.spawn,
// whose core starts the child; leaving the loop kills it.
func processSpawn(c *host.Call) (host.Stream, error) {
	e, _, err := spawnInput(c)
	if err != nil {
		return nil, err
	}
	pieces := 0
	st, err := c.RaiseStream(host.Event{Name: "process.spawn", Input: e, CoreStream: func(ctx context.Context, e host.Value) (host.Stream, error) {
		var in *string
		if s, ok := jsrt.Field(e, "input"); ok {
			if str, ok := s.(string); ok {
				in = &str
			}
		}
		cc := *c
		cc.Ctx = ctx
		ch, err := startChild(&cc, "spawn", e, in, false)
		if err != nil {
			return nil, err
		}
		return &host.ChanStream{C: ch.pieces, Result: func() (host.Value, error) {
			<-ch.done
			return ch.result, ch.err
		}, Stop: ch.kill}, nil
	}})
	if err != nil {
		return nil, err
	}
	return &spawnStream{Stream: st, pieces: &pieces}, nil
}

// spawnStream words a deny once the child handed up output: "$.process
// .spawn ran, and a plugin withheld its result: <reason>".
type spawnStream struct {
	host.Stream
	pieces *int
}

func (s *spawnStream) Next(ctx context.Context) (host.Value, bool, error) {
	v, done, err := s.Stream.Next(ctx)
	if err != nil {
		return v, done, err
	}
	if done {
		if d, ok := jsrt.Field(v, "deny"); ok {
			if *s.pieces > 0 {
				return nil, true, &host.Failed{Text: fmt.Sprintf("$.process.spawn ran, and a plugin withheld its result: %v", d)}
			}
			return nil, true, &host.Refusal{Reason: fmt.Sprint(d)}
		}
		return v, true, nil
	}
	*s.pieces++
	return v, false, nil
}

// --- hookEnv -------------------------------------------------------------------

func hookEnv(c *host.Call) (host.Value, error) {
	o := jsrt.NewObject()
	add := func(name, v string) {
		for _, kv := range envx.Pair(name, v) {
			k, val, _ := strings.Cut(kv, "=")
			o.Set(k, val)
		}
	}
	// A command hook's session variables (envx.SessionEnv, Claude Code
	// 2.1.341).
	entry := envx.EntrypointSDKCLI
	if c.Session.IsInteractive {
		entry = envx.EntrypointCLI
	}
	for _, kv := range envx.SessionEnv(envx.PlaceHook, envx.SessionVars{
		SessionID: c.Session.ID, Entrypoint: entry, Attended: c.Session.IsInteractive,
		ProjectDir: cwdOf(c), PID: os.Getpid(), Version: version.Version,
	}) {
		k, val, _ := strings.Cut(kv, "=")
		o.Set(k, val)
	}
	add("CLAUDE_PROJECT_DIR", cwdOf(c))
	add("CLAUDE_PLUGIN_ROOT", c.Mod.Root)
	if c.Session.ConfigDir != "" {
		id := c.Mod.Provenance
		if id == "" {
			id = c.Mod.Name + "@inline"
		}
		data := filepath.Join(c.Session.ConfigDir, "plugins", "data", plugins.DataDirName(id))
		if err := os.MkdirAll(data, 0o700); err != nil {
			return nil, fmt.Errorf("the plugin's data folder cannot be made: %v", err)
		}
		add("CLAUDE_PLUGIN_DATA", data)
	}
	if tp := os.Getenv("TRACEPARENT"); tp != "" {
		o.Set("TRACEPARENT", tp)
	}
	return o, nil
}

// --- held children: open, send, end, read, signal, close ----------------------

type heldChild struct {
	*child
	owner   string // the mod load (ModInfo.ID or name) that opened it
	subject *jsrt.Object
	sendMu  sync.Mutex
	queued  int
	readMu  sync.Mutex
	ended   bool
}

var (
	heldMu sync.Mutex
	held   = map[string]*heldChild{}
)

func ownerOf(c *host.Call) string {
	if c.Mod.ID != "" {
		return c.Mod.ID
	}
	return c.Mod.Name + "@" + c.Mod.Root
}

func openInput(c *host.Call) (host.Value, error) {
	req, ok := c.Arg(0).(*jsrt.Object)
	if !ok {
		return nil, errors.New("takes { argv, cwd, env }")
	}
	if _, err := argvOf(fieldOf(req, "argv")); err != nil {
		return nil, err
	}
	e := req.Clone()
	e.Delete("input")
	return e, nil
}

func childOpen(c *host.Call) (host.Value, error) {
	e := c.Input
	ch, err := startChild(c, "open", e, nil, true)
	if err != nil {
		return nil, err
	}
	var tok [12]byte
	_, _ = rand.Read(tok[:])
	token := "child_" + hex.EncodeToString(tok[:])
	argv, _ := jsrt.Field(e, "argv")
	subject := jsrt.NewObject("argv", argv, "cwd", ch.cmd.Dir)
	if ch.cmd.Process != nil {
		subject.Set("pid", float64(ch.cmd.Process.Pid))
	}
	heldMu.Lock()
	held[token] = &heldChild{child: ch, owner: ownerOf(c), subject: subject}
	heldMu.Unlock()
	go func() {
		// The module's end (unload, reload, session exit) ends the child.
		select {
		case <-c.Ctx.Done():
			ch.kill()
		case <-ch.done:
		}
	}()
	out := jsrt.NewObject("token", token)
	if p, ok := subject.Get("pid"); ok {
		out.Set("pid", p)
	}
	return out, nil
}

// childInput builds e for a use of a token: the token, the child it
// stands for (subject), and the call's own fields.
func childInput(kind string) func(c *host.Call) (host.Value, error) {
	return func(c *host.Call) (host.Value, error) {
		a := c.Arg(0)
		token := jsrt.StringField(a, "token")
		hc, err := heldOf(c, token)
		if err != nil {
			return nil, err
		}
		e := jsrt.NewObject("token", token, "subject", hc.subject.Clone())
		switch kind {
		case "send":
			if b64 := jsrt.StringField(a, "base64"); b64 != "" {
				raw, err := base64.StdEncoding.DecodeString(b64)
				if err != nil {
					return nil, errors.New("base64 does not decode")
				}
				e.Set("text", toText(raw))
				e.Set("base64", b64)
			} else {
				t, ok := jsrt.Field(a, "text")
				s, isStr := t.(string)
				if !ok || !isStr {
					return nil, errors.New("takes { token, text } or { token, base64 }")
				}
				e.Set("text", s)
			}
		case "read":
			as := jsrt.StringField(a, "as")
			if as == "" {
				as = "text"
			}
			e.Set("as", as)
		case "signal":
			sig := jsrt.StringField(a, "signal")
			if sig == "" {
				sig = "SIGTERM"
			}
			if _, ok := signalOf(sig); !ok {
				return nil, fmt.Errorf("%q is no signal this call sends", sig)
			}
			to := jsrt.StringField(a, "to")
			if to == "" {
				to = "child"
			}
			e.Set("signal", sig)
			e.Set("to", to)
		}
		return e, nil
	}
}

func heldOf(c *host.Call, token string) (*heldChild, error) {
	heldMu.Lock()
	hc := held[token]
	heldMu.Unlock()
	if hc == nil || hc.owner != ownerOf(c) {
		return nil, errors.New("the token is no child this load holds open")
	}
	return hc, nil
}

func childSend(c *host.Call) (host.Value, error) {
	hc, err := heldOf(c, jsrt.StringField(c.Input, "token"))
	if err != nil {
		return nil, err
	}
	data, err := content(c.Input)
	if err != nil {
		return nil, err
	}
	if len(data) > ByteLimit {
		return nil, fmt.Errorf("a send is at most %d bytes", ByteLimit)
	}
	hc.sendMu.Lock()
	defer hc.sendMu.Unlock()
	if hc.ended {
		return nil, errors.New("the child's input is closed")
	}
	// Each send is heard at process.spawn with input its text.
	e := jsrt.NewObject("argv", fieldOf(hc.subject, "argv"), "cwd", jsrt.StringField(hc.subject, "cwd"),
		"input", jsrt.StringField(c.Input, "text"), "child", jsrt.StringField(c.Input, "token"))
	if b64, ok := jsrt.Field(c.Input, "base64"); ok {
		e.Set("base64", b64)
	}
	if h := c.Host(); h != nil && h.Hooked("process.spawn") {
		st, err := c.RaiseStream(host.Event{Name: "process.spawn", Input: e, CoreStream: func(_ context.Context, got host.Value) (host.Stream, error) {
			if d, err := content(jsrt.NewObject("text", jsrt.StringField(got, "input"), "base64", fieldOf(got, "base64"))); err == nil {
				data = d
			} else if _, has := jsrt.Field(got, "base64"); !has {
				data = []byte(jsrt.StringField(got, "input"))
			}
			return host.DoneStream(jsrt.NewObject("code", nil, "signal", nil)), nil
		}})
		if err != nil {
			return nil, err
		}
		for {
			v, done, err := st.Next(c.Ctx)
			if err != nil {
				return nil, err
			}
			if done {
				if d, ok := jsrt.Field(v, "deny"); ok {
					return nil, &host.Refusal{Reason: fmt.Sprint(d)}
				}
				break
			}
		}
	}
	if _, err := hc.stdin.Write(data); err != nil {
		return nil, fmt.Errorf("the pipe did not take it: %v", err)
	}
	return jsrt.Undefined{}, nil
}

func childEnd(c *host.Call) (host.Value, error) {
	hc, err := heldOf(c, jsrt.StringField(c.Input, "token"))
	if err != nil {
		return nil, err
	}
	hc.sendMu.Lock()
	defer hc.sendMu.Unlock()
	if !hc.ended {
		hc.ended = true
		_ = hc.stdin.Close()
	}
	return jsrt.Undefined{}, nil
}

func childRead(c *host.Call) (host.Value, error) {
	token := jsrt.StringField(c.Input, "token")
	hc, err := heldOf(c, token)
	if err != nil {
		return nil, err
	}
	hc.readMu.Lock()
	defer hc.readMu.Unlock()
	select {
	case p, ok := <-hc.pieces:
		if !ok {
			<-hc.done
			heldMu.Lock()
			delete(held, token)
			heldMu.Unlock()
			if hc.err != nil {
				return nil, hc.err
			}
			return jsrt.NewObject("exit", hc.result), nil
		}
		if jsrt.StringField(c.Input, "as") == "bytes" {
			b64 := jsrt.StringField(p, "base64")
			if b64 == "" {
				b64 = base64.StdEncoding.EncodeToString([]byte(jsrt.StringField(p, "text")))
			}
			return jsrt.NewObject("stream", jsrt.StringField(p, "stream"), "base64", b64), nil
		}
		if o, ok := p.(*jsrt.Object); ok {
			o = o.Clone()
			o.Delete("base64")
			return o, nil
		}
		return p, nil
	case <-c.Ctx.Done():
		return nil, c.Ctx.Err()
	}
}

func childSignal(c *host.Call) (host.Value, error) {
	hc, err := heldOf(c, jsrt.StringField(c.Input, "token"))
	if err != nil {
		return nil, err
	}
	select {
	case <-hc.done:
		return nil, errors.New("the child has exited")
	default:
	}
	sig, _ := signalOf(jsrt.StringField(c.Input, "signal"))
	pid := hc.cmd.Process.Pid
	if jsrt.StringField(c.Input, "to") == "group" {
		pid = -pid
	}
	if err := syscall.Kill(pid, sig); err != nil {
		return nil, failed("process.signal", strconv.Itoa(hc.cmd.Process.Pid), err)
	}
	return jsrt.Undefined{}, nil
}

func childClose(c *host.Call) (host.Value, error) {
	token := jsrt.StringField(c.Input, "token")
	hc, err := heldOf(c, token)
	if err != nil {
		return nil, err
	}
	heldMu.Lock()
	delete(held, token)
	heldMu.Unlock()
	hc.kill()
	return jsrt.Undefined{}, nil
}
