package parity

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

// runSDK runs a program in the sdk mode: it writes the steps' lines on
// its stdin, answers its control requests and returns what it wrote.
func runSDK(ctx context.Context, bin string, args, env []string, dir string, steps []SDKStep, served func(rule string) int, timeout time.Duration) (int, string, string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = env
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return -1, "", "", err
	}
	outPipe, err := cmd.StdoutPipe()
	if err != nil {
		return -1, "", "", err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return -1, "", "", err
	}
	d := &sdkDriver{in: stdin, answers: map[string]json.RawMessage{}, errors: map[string]string{}, lines: make(chan string, 1024)}
	var stdout bytes.Buffer
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		defer close(d.lines)
		sc := bufio.NewScanner(outPipe)
		sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
		for sc.Scan() {
			line := sc.Text()
			stdout.WriteString(line + "\n")
			d.answer(line)
			select {
			case d.lines <- line:
			default:
			}
		}
	}()
	for _, st := range steps {
		switch {
		case len(st.Send) > 0:
			if bytes.Contains(st.Send, []byte("notifications/tools/list_changed")) {
				d.mu.Lock()
				d.grown = true
				d.mu.Unlock()
			}
			d.write(st.Send)
		case st.Answer != "":
			d.mu.Lock()
			if st.Error != "" {
				d.errors[st.Answer] = st.Error
				delete(d.answers, st.Answer)
			} else {
				d.answers[st.Answer] = st.Response
				delete(d.errors, st.Answer)
			}
			d.mu.Unlock()
		case st.Wait != "":
			re, err := regexp.Compile(st.Wait)
			if err != nil {
				return -1, "", "", err
			}
			t := st.Timeout
			if t == 0 {
				t = 30
			}
			if !d.wait(re, time.Duration(t)*time.Second) {
				fmt.Fprintf(os.Stderr, "parity: %s: no line matching %s within %d s; going on\n", filepath.Base(bin), st.Wait, t)
			}
		case st.Served != "":
			t := st.Timeout
			if t == 0 {
				t = 60
			}
			for end := time.Now().Add(time.Duration(t) * time.Second); served(st.Served) == 0 && ctx.Err() == nil; time.Sleep(10 * time.Millisecond) {
				if time.Now().After(end) {
					return -1, stdout.String(), stderr.String(), fmt.Errorf("no request for the rule %s within %d s", st.Served, t)
				}
			}
		case st.Sleep > 0:
			time.Sleep(time.Duration(st.Sleep) * time.Millisecond)
		case st.Close:
			_ = stdin.Close()
		}
	}
	_ = stdin.Close()
	<-readDone
	err = cmd.Wait()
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

type sdkDriver struct {
	mu      sync.Mutex
	in      io.Writer
	answers map[string]json.RawMessage
	errors  map[string]string
	lines   chan string
	// grown: the host sent calc2 notifications/tools/list_changed.
	grown bool
}

func (d *sdkDriver) write(line []byte) {
	var b bytes.Buffer
	if json.Compact(&b, line) != nil {
		b.Reset()
		b.Write(bytes.TrimSpace(line))
	}
	b.WriteByte('\n')
	d.mu.Lock()
	defer d.mu.Unlock()
	_, _ = d.in.Write(b.Bytes())
}

// wait reports whether a line matched, or the program ended, in time.
func (d *sdkDriver) wait(re *regexp.Regexp, timeout time.Duration) bool {
	t := time.NewTimer(timeout)
	defer t.Stop()
	for {
		select {
		case l, ok := <-d.lines:
			if !ok || re.MatchString(l) {
				return true
			}
		case <-t.C:
			return false
		}
	}
}

// answer answers a control request of the program from the registered
// answers.
func (d *sdkDriver) answer(line string) {
	var m struct {
		Type      string         `json:"type"`
		RequestID string         `json:"request_id"`
		Request   map[string]any `json:"request"`
	}
	if json.Unmarshal([]byte(line), &m) != nil || m.Type != "control_request" {
		return
	}
	sub, _ := m.Request["subtype"].(string)
	d.mu.Lock()
	resp, ok := d.answers[sub]
	fail, failing := d.errors[sub]
	grown := d.grown
	d.mu.Unlock()
	if failing {
		b, _ := json.Marshal(map[string]any{"type": "control_response", "response": map[string]any{
			"subtype": "error", "request_id": m.RequestID, "error": fail}})
		go d.write(b)
		return
	}
	if !ok {
		return
	}
	var body any
	if sub == "mcp_message" && string(resp) == `"calc"` {
		body = calcServer(m.Request, false, false)
	} else if sub == "mcp_message" && string(resp) == `"calc2"` {
		body = calcServer(m.Request, true, grown)
	} else {
		in, _ := json.Marshal(m.Request["input"])
		_ = json.Unmarshal([]byte(strings.ReplaceAll(string(resp), `"{{input}}"`, string(in))), &body)
	}
	b, _ := json.Marshal(map[string]any{"type": "control_response", "response": map[string]any{
		"subtype": "success", "request_id": m.RequestID, "response": body}})
	go d.write(b)
}

// calcServer is a small SDK MCP server with one tool, add; listChanged
// advertises tools.listChanged, and grown lists mul too.
func calcServer(req map[string]any, listChanged, grown bool) any {
	msg, _ := req["message"].(map[string]any)
	id, hasID := msg["id"]
	var res any = map[string]any{}
	switch msg["method"] {
	case "initialize":
		params, _ := msg["params"].(map[string]any)
		tools := map[string]any{}
		if listChanged {
			tools["listChanged"] = true
		}
		res = map[string]any{"protocolVersion": params["protocolVersion"], "capabilities": map[string]any{"tools": tools},
			"serverInfo": map[string]any{"name": "calc", "version": "1.0.0"}}
	case "tools/list":
		schema := map[string]any{"type": "object", "properties": map[string]any{"a": map[string]any{"type": "number"},
			"b": map[string]any{"type": "number"}}, "required": []any{"a", "b"}}
		list := []any{map[string]any{"name": "add", "description": "Add two numbers", "inputSchema": schema}}
		if grown {
			list = append(list, map[string]any{"name": "mul", "description": "Multiply two numbers", "inputSchema": schema})
		}
		res = map[string]any{"tools": list}
	case "tools/call":
		params, _ := msg["params"].(map[string]any)
		args, _ := params["arguments"].(map[string]any)
		a, _ := args["a"].(float64)
		b, _ := args["b"].(float64)
		res = map[string]any{"content": []any{map[string]any{"type": "text", "text": fmt.Sprint(a + b)}}}
	}
	if !hasID {
		id = 0
	}
	return map[string]any{"mcp_response": map[string]any{"jsonrpc": "2.0", "id": id, "result": res}}
}
