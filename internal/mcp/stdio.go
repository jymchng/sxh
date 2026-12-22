package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/execution"
	"io"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

// maxMessageBytes bounds one JSON-RPC message from a server: Claude
// Code's 16 MiB (2.1.346 bundle). A stdio server that writes more
// without a line end is disconnected (errStdoutOverflow); a remote
// server's longer response or event fails its request.
const maxMessageBytes = 16 << 20

// Claude Code's texts for a message over maxMessageBytes.
var (
	errStdoutOverflow   = errors.New("wrote >16MB to stdout without a JSON-RPC message boundary. The server is likely writing logs or other non-protocol data to stdout instead of stderr. Disconnecting to prevent unbounded memory growth.")
	errResponseTooLarge = errors.New("sent a response larger than 16MB (counted after decompression), so sxh stopped reading it.")
	errEventTooLarge    = errors.New("sent more than 16MB in one event of an event stream (no blank line ended it), so sxh stopped reading it.")
)

// stderrTail is how much of a stdio server's stderr is kept for error
// reports.
const stderrTail = 4 << 10

type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > stderrTail {
		t.buf = t.buf[len(t.buf)-stderrTail:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.buf))
}

// stdioTransport speaks newline-delimited JSON-RPC with a child process.
type stdioTransport struct {
	cmd    *exec.Cmd
	group  execution.Group // the server's process group (execution.Group)
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr *tailBuffer
	// onStderr, when set, also receives each stderr line.
	onStderr func(string)

	writeMu sync.Mutex

	doneCh    chan struct{}
	closeOnce sync.Once
	errMu     sync.Mutex
	endErr    error
	closing   bool
}

// newStdioTransport prepares (does not start) a child process transport.
// env entries ("K=V") are added to the daemon's environment.
//
// Claude Code's two switches apply:
//   - CLAUDE_CODE_SHELL_PREFIX wraps the start: the prefix runs with the
//     command and its arguments joined by spaces as its one argument;
//   - CLAUDE_CODE_MCP_ALLOWLIST_ENV=1 gives the server a baseline
//     environment (BaselineEnv) in place of the daemon's whole one.
func newStdioTransport(command string, args []string, env []string, dir string) *stdioTransport {
	if prefix := strings.TrimSpace(envx.Get("CLAUDE_CODE_SHELL_PREFIX")); prefix != "" {
		command, args = prefix, []string{strings.Join(append([]string{command}, args...), " ")}
	}
	cmd := exec.Command(command, args...)
	cmd.Dir = dir
	base := envx.Environ()
	if envTruthy(envx.Get("CLAUDE_CODE_MCP_ALLOWLIST_ENV")) {
		base = BaselineEnv(base)
	}
	cmd.Env = append(base, env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return &stdioTransport{cmd: cmd, stderr: &tailBuffer{}, doneCh: make(chan struct{})}
}

func (t *stdioTransport) start(handle func([]byte)) error {
	var err error
	if t.stdin, err = t.cmd.StdinPipe(); err != nil {
		return err
	}
	if t.stdout, err = t.cmd.StdoutPipe(); err != nil {
		return err
	}
	t.cmd.Stderr = t.stderr
	var lines *lineWriter
	if t.onStderr != nil {
		lines = &lineWriter{line: t.onStderr}
		t.cmd.Stderr = io.MultiWriter(t.stderr, lines)
	}
	if err := t.cmd.Start(); err != nil {
		return fmt.Errorf("mcp: start %s: %w", t.cmd.Path, err)
	}
	t.group = execution.GroupOf(t.cmd.Process.Pid)
	go func() {
		r := bufio.NewReaderSize(t.stdout, 64<<10)
		var readErr error
		for {
			line, err := readLine(r, maxMessageBytes, errStdoutOverflow)
			if len(line) > 0 {
				handle(line)
			}
			if err != nil {
				if !errors.Is(err, io.EOF) {
					readErr = err
				}
				break
			}
		}
		waitErr := t.cmd.Wait()
		if lines != nil {
			lines.flush() // a last line with no line end
		}
		t.errMu.Lock()
		if !t.closing {
			switch {
			case readErr != nil:
				t.endErr = readErr
			case waitErr != nil:
				t.endErr = fmt.Errorf("server process exited: %v", waitErr)
			default:
				t.endErr = errors.New("server process exited")
			}
			if tail := t.stderr.String(); tail != "" {
				t.endErr = fmt.Errorf("%v; stderr: %s", t.endErr, tail)
			}
		}
		t.errMu.Unlock()
		t.closeOnce.Do(func() { close(t.doneCh) })
	}()
	return nil
}

// readLine reads one line of at most max bytes (longer lines are an
// error: the stream cannot be resynchronised safely).
func readLine(r *bufio.Reader, max int, over error) ([]byte, error) {
	var out []byte
	for {
		chunk, err := r.ReadSlice('\n')
		out = append(out, chunk...)
		if len(out) > max {
			return nil, over
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		return out, err
	}
}

func (t *stdioTransport) send(_ context.Context, msg []byte) error {
	select {
	case <-t.doneCh:
		return &connError{err: ErrClosed, notRun: true}
	default:
	}
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	buf := make([]byte, 0, len(msg)+1)
	buf = append(buf, msg...)
	buf = append(buf, '\n')
	_, err := t.stdin.Write(buf)
	return err
}

func (t *stdioTransport) setProtocolVersion(string) {}

func (t *stdioTransport) close() error {
	t.errMu.Lock()
	t.closing = true
	t.errMu.Unlock()
	if t.cmd.Process == nil {
		t.closeOnce.Do(func() { close(t.doneCh) })
		return nil
	}
	// MCP shutdown: close stdin, give the server a moment, then kill
	// the whole process group.
	_ = t.stdin.Close()
	select {
	case <-t.doneCh:
		return nil
	case <-time.After(2 * time.Second):
	}
	_ = t.group.Signal(syscall.SIGKILL)
	_ = t.stdout.Close()
	select {
	case <-t.doneCh:
	case <-time.After(2 * time.Second):
	}
	return nil
}

func (t *stdioTransport) done() <-chan struct{} { return t.doneCh }

func (t *stdioTransport) err() error {
	t.errMu.Lock()
	defer t.errMu.Unlock()
	return t.endErr
}

// pipeTransport speaks newline-delimited JSON-RPC over an arbitrary
// reader/writer pair (in-process servers in tests).
type pipeTransport struct {
	r       io.ReadCloser
	w       io.WriteCloser
	writeMu sync.Mutex
	doneCh  chan struct{}
	once    sync.Once
}

func newPipeTransport(r io.ReadCloser, w io.WriteCloser) *pipeTransport {
	return &pipeTransport{r: r, w: w, doneCh: make(chan struct{})}
}

func (t *pipeTransport) start(handle func([]byte)) error {
	go func() {
		r := bufio.NewReaderSize(t.r, 64<<10)
		for {
			line, err := readLine(r, maxMessageBytes, errStdoutOverflow)
			if len(line) > 0 {
				handle(line)
			}
			if err != nil {
				break
			}
		}
		t.once.Do(func() { close(t.doneCh) })
	}()
	return nil
}

func (t *pipeTransport) send(_ context.Context, msg []byte) error {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	_, err := t.w.Write(append(append([]byte(nil), msg...), '\n'))
	return err
}

func (t *pipeTransport) setProtocolVersion(string) {}

func (t *pipeTransport) close() error {
	_ = t.w.Close()
	_ = t.r.Close()
	t.once.Do(func() { close(t.doneCh) })
	return nil
}

// DialPipe performs the MCP handshake over an in-process reader/writer
// pair speaking newline-delimited JSON-RPC (tests, embedded servers).
func DialPipe(ctx context.Context, r io.ReadCloser, w io.WriteCloser, self ClientInfo, onNotification func(method string, params json.RawMessage)) (*Client, error) {
	return DialPipeWith(ctx, r, w, self, Handlers{Notification: onNotification})
}

// DialPipeWith is DialPipe with a request handler.
func DialPipeWith(ctx context.Context, r io.ReadCloser, w io.WriteCloser, self ClientInfo, h Handlers) (*Client, error) {
	c, err := newClient(newPipeTransport(r, w), h)
	if err != nil {
		return nil, err
	}
	if err := c.initialize(ctx, self); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

func (t *pipeTransport) done() <-chan struct{} { return t.doneCh }
func (t *pipeTransport) err() error            { return nil }

// baselineEnvNames are the variables a stdio server inherits under
// CLAUDE_CODE_MCP_ALLOWLIST_ENV: the MCP SDK's default inherited
// environment.
var baselineEnvNames = map[string]bool{
	"HOME": true, "LOGNAME": true, "PATH": true, "SHELL": true, "TERM": true, "USER": true,
}

// BaselineEnv keeps the baseline variables of env ("K=V" entries). A
// value that starts with "()" is a shell function and is dropped, as
// the SDK does.
func BaselineEnv(env []string) []string {
	out := make([]string, 0, len(baselineEnvNames))
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if ok && baselineEnvNames[k] && !strings.HasPrefix(v, "()") {
			out = append(out, kv)
		}
	}
	return out
}

// envTruthy reads a switch as Claude Code does: 1, true, yes, on.
func envTruthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}
