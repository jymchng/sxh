// Command daemonload drives a real sxh-daemon with scripted turns served
// by a local OpenAI-compatible stub, and reports the daemon-side overhead
// of each turn (OWN-070, docs/perf/research/daemon.md):
//
//   - pre-request: turn.submit sent -> first provider request received;
//   - per-tool gap: a tool-call response ended -> the next provider
//     request received (tool execution, permission checks, hooks,
//     persistence and request building, all daemon side);
//   - tail: final answer streamed -> turn.completed received;
//   - daemon CPU (utime+stime) per turn and per streamed token, RSS,
//     goroutines (when the daemon was built with the pprof overlay).
//
// It is a measurement tool, not a test: nothing runs it in CI.
//
//	go run ./scripts/perf/daemonload -daemon /path/to/sxh-daemon \
//	    -turns 50 -tools 5 -tokens 400 -outbytes 20000
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/sxh-io/sxh/pkg/client"
)

type stub struct {
	mu       sync.Mutex
	tools    int // tool calls per turn before the final answer
	tokens   int // streamed tokens of the final answer
	tokenGap time.Duration
	toolName string
	toolArgs string
	turnReqs int // requests seen in the current turn
	reqTimes []time.Time
	reqBytes []int
	endTimes []time.Time // when each response finished streaming
	extra    int         // requests outside the scripted shape
}

func (s *stub) reset() {
	s.mu.Lock()
	s.turnReqs, s.reqTimes, s.reqBytes, s.endTimes = 0, nil, nil, nil
	s.mu.Unlock()
}

func (s *stub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"perf-model","object":"model"}]}`)
		return
	}
	body, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	idx := s.turnReqs
	s.turnReqs++
	s.reqTimes = append(s.reqTimes, now)
	s.reqBytes = append(s.reqBytes, len(body))
	tools, tokens, gap, name, args := s.tools, s.tokens, s.tokenGap, s.toolName, s.toolArgs
	s.mu.Unlock()

	w.Header().Set("Content-Type", "text/event-stream")
	fl, _ := w.(http.Flusher)
	send := func(v any) {
		b, _ := json.Marshal(v)
		fmt.Fprintf(w, "data: %s\n\n", b)
		if fl != nil {
			fl.Flush()
		}
	}
	chunk := func(delta map[string]any, finish any) map[string]any {
		return map[string]any{"id": "chatcmpl-perf", "object": "chat.completion.chunk", "model": "perf-model",
			"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}}
	}
	usage := map[string]any{"id": "chatcmpl-perf", "object": "chat.completion.chunk", "model": "perf-model", "choices": []any{},
		"usage": map[string]any{"prompt_tokens": len(body) / 4, "completion_tokens": 20}}
	if idx < tools {
		send(chunk(map[string]any{"role": "assistant", "content": ""}, nil))
		send(chunk(map[string]any{"tool_calls": []any{map[string]any{
			"index": 0, "id": fmt.Sprintf("call_%d_%d", time.Now().UnixNano(), idx), "type": "function",
			"function": map[string]any{"name": name, "arguments": args}}}}, nil))
		send(chunk(map[string]any{}, "tool_calls"))
	} else {
		send(chunk(map[string]any{"role": "assistant", "content": ""}, nil))
		for i := 0; i < tokens; i++ {
			tok := "tok "
			if i%12 == 11 {
				tok = "line\n"
			}
			send(chunk(map[string]any{"content": tok}, nil))
			if gap > 0 {
				time.Sleep(gap)
			}
		}
		send(chunk(map[string]any{}, "stop"))
	}
	send(usage)
	_, _ = io.WriteString(w, "data: [DONE]\n\n")
	if fl != nil {
		fl.Flush()
	}
	s.mu.Lock()
	s.endTimes = append(s.endTimes, time.Now())
	s.mu.Unlock()
}

// procStat returns utime+stime (clock ticks) and RSS pages of pid.
func procStat(pid int) (cpu int64, rssKB int64) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, 0
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	f := strings.Fields(s[i+2:])
	ut, _ := strconv.ParseInt(f[11], 10, 64)
	st, _ := strconv.ParseInt(f[12], 10, 64)
	rss, _ := strconv.ParseInt(f[21], 10, 64)
	return ut + st, rss * int64(os.Getpagesize()) / 1024
}

func goroutines(addr string) int {
	if addr == "" {
		return -1
	}
	resp, err := http.Get("http://" + addr + "/debug/pprof/goroutine?debug=1")
	if err != nil {
		return -1
	}
	// The body is read to the end so the connection is reused (an
	// abandoned one leaves a goroutine in the daemon's pprof server).
	defer func() { _, _ = io.Copy(io.Discard, resp.Body); resp.Body.Close() }()
	line, _ := bufio.NewReader(resp.Body).ReadString('\n')
	// "goroutine profile: total N"
	f := strings.Fields(line)
	if len(f) == 0 {
		return -1
	}
	n, _ := strconv.Atoi(f[len(f)-1])
	return n
}

// sqlCount fetches (and resets) the statement counters of a daemon built
// with the SQL counting overlay; "" when unavailable.
func sqlCount(addr string) string {
	if addr == "" {
		return ""
	}
	resp, err := http.Get("http://" + addr + "/debug/sqlcount?reset=1")
	if err != nil || resp.StatusCode != http.StatusOK {
		return ""
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

func ms(d time.Duration) string { return fmt.Sprintf("%.1f", float64(d.Microseconds())/1000) }

func main() {
	var (
		daemon    = flag.String("daemon", "", "sxh-daemon binary")
		dir       = flag.String("dir", "", "scratch directory (default: a new temp dir)")
		turns     = flag.Int("turns", 10, "turns to run")
		ntools    = flag.Int("tools", 0, "tool calls per turn")
		tokens    = flag.Int("tokens", 200, "streamed tokens of each final answer")
		tokGap    = flag.Duration("tokengap", 0, "pause between streamed tokens")
		outBytes  = flag.Int("outbytes", 2000, "size of the file each Read call reads")
		tool      = flag.String("tool", "Read", "tool the scripted calls use: Read or Bash")
		hooks     = flag.Int("hooks", 0, "PreToolUse+PostToolUse command hooks (each runs `true N`)")
		pprof     = flag.String("pprof", "", "pprof listen address passed as SXH_PERF_PPROF (overlay build)")
		live      = flag.String("live", "", "live OpenAI-compatible base URL instead of the stub (pre-request timing only)")
		idle      = flag.Duration("idle", 0, "after the turns, measure idle CPU for this long")
		every     = flag.Int("every", 1, "print one line every N turns")
		noCompact = flag.Bool("nocompact", false, "turn automatic compaction off (long-session runs)")
		wrap      = flag.String("wrap", "", "command prefix for the daemon, e.g. \"strace -f -c -o out.txt\" (CPU columns then show the wrapper)")
		seedTurns = flag.Int("seedturns", 0, "turns run first, not measured, to grow the session (with -seedtools tool calls each)")
		seedTools = flag.Int("seedtools", 20, "tool calls per seed turn")
		reuse     = flag.String("session", "", "use this existing session (with -dir of an earlier run) instead of creating one")
		ctxProbe  = flag.Int("ctxprobe", 0, "after each measured turn, time this many session.context calls (p50 printed at the end)")
	)
	flag.Parse()
	if *daemon == "" {
		fmt.Fprintln(os.Stderr, "-daemon is required")
		os.Exit(2)
	}
	if *dir == "" {
		d, err := os.MkdirTemp("", "sxhperf-")
		if err != nil {
			panic(err)
		}
		*dir = d
	}
	home := filepath.Join(*dir, "home")
	ws := filepath.Join(*dir, "ws")
	data := filepath.Join(*dir, "data")
	for _, p := range []string{home, ws, data, filepath.Join(home, ".sxh")} {
		_ = os.MkdirAll(p, 0o700)
	}
	// Workspace: a git repository with one file the Read calls read.
	content := strings.Repeat("0123456789abcdef perf line of a source file\n", *outBytes/44+1)[:*outBytes]
	target := filepath.Join(ws, "big.txt")
	_ = os.WriteFile(target, []byte(content), 0o600)
	_ = exec.Command("git", "-C", ws, "init", "-q").Run()

	st := &stub{tools: *ntools, tokens: *tokens, tokenGap: *tokGap, toolName: *tool}
	if *tool == "Bash" {
		a, _ := json.Marshal(map[string]any{"command": "head -c " + strconv.Itoa(*outBytes) + " big.txt", "description": "read"})
		st.toolArgs = string(a)
	} else {
		a, _ := json.Marshal(map[string]any{"file_path": target})
		st.toolArgs = string(a)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	go func() { _ = http.Serve(ln, st) }()
	base := "http://" + ln.Addr().String() + "/v1"
	model := "perf-model"
	if *live != "" {
		base, model = *live, "gpt-6-luna"
	}

	sock := filepath.Join(*dir, "s.sock")
	cfg := map[string]any{
		"daemon": map[string]any{
			"dataDir": data, "database": map[string]any{"path": filepath.Join(data, "sxh.db")},
			"socket": map[string]any{"path": sock}, "http": map[string]any{"enabled": false},
			"artifacts":   map[string]any{"dir": filepath.Join(data, "artifacts")},
			"log":         map[string]any{"level": "info", "format": "text"},
			"permissions": map[string]any{"defaultEffect": "allow", "rules": []any{}},
			"workspace":   map[string]any{"requireTrust": false},
			"agents":      map[string]any{"autoName": false, "disableSubagentHandback": true},
		},
		"model": "perf/" + model,
		"providers": map[string]any{
			"fake": map[string]any{"type": "fake", "model": "sxh-fake-1"},
			"perf": map[string]any{"type": "openai", "model": model, "baseUrl": base, "apiKeyEnv": "SXH_PERF_KEY", "timeout": "120s"},
		},
		"permissions":              map[string]any{"defaultMode": "default"},
		"promptSuggestionEnabled":  false,
		"awaySummaryEnabled":       false,
		"skipAutoPermissionPrompt": true,
	}
	// User settings (~/.sxh/settings.json): hooks and compaction.
	user := map[string]any{}
	if *hooks > 0 {
		var hs []any
		for i := 0; i < *hooks; i++ {
			// Distinct commands: identical hook commands run once.
			hs = append(hs, map[string]any{"type": "command", "command": fmt.Sprintf("true %d", i)})
		}
		user["hooks"] = map[string]any{
			"PreToolUse":  []any{map[string]any{"matcher": "*", "hooks": hs}},
			"PostToolUse": []any{map[string]any{"matcher": "*", "hooks": hs}},
		}
	}
	if *noCompact {
		user["autoCompactEnabled"] = false
	}
	if len(user) > 0 {
		b, _ := json.Marshal(user)
		_ = os.WriteFile(filepath.Join(home, ".sxh", "settings.json"), b, 0o600)
	}
	raw, _ := json.MarshalIndent(cfg, "", "  ")
	cfgPath := filepath.Join(*dir, "daemon-settings.json")
	_ = os.WriteFile(cfgPath, raw, 0o600)
	logf, _ := os.Create(filepath.Join(*dir, "daemon.log"))
	argv := append(strings.Fields(*wrap), *daemon, "-settings", cfgPath)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = *dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "LANG=C.UTF-8",
		"XDG_RUNTIME_DIR=" + filepath.Join(home, ".run"), "XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"XDG_CACHE_HOME=" + filepath.Join(home, ".cache"), "XDG_STATE_HOME=" + filepath.Join(home, ".state"),
		"TMPDIR=" + os.TempDir(), "SXH_PERF_KEY=dummy", "SXH_PERF_PPROF=" + *pprof}
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		panic(err)
	}
	pid := cmd.Process.Pid
	defer func() {
		// A wrapper (strace) does not pass SIGTERM on: the daemon is
		// signalled directly.
		if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/task/%d/children", pid, pid)); err == nil && *wrap != "" {
			for _, f := range strings.Fields(string(b)) {
				if child, err := strconv.Atoi(f); err == nil {
					_ = syscall.Kill(child, syscall.SIGTERM)
				}
			}
		} else {
			_ = cmd.Process.Signal(syscall.SIGTERM)
		}
		_, _ = cmd.Process.Wait()
	}()
	fmt.Printf("# daemon pid %d dir %s\n", pid, *dir)

	ctx := context.Background()
	runID := time.Now().UnixNano() // idempotency keys unique per run (a reused session keeps the old ones)
	var c *client.Client
	t0 := time.Now()
	for {
		cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		c, err = client.DialUnix(cctx, sock, client.Options{ClientID: "perf"})
		if err == nil {
			_, err = c.Health(cctx)
		}
		cancel()
		if err == nil {
			break
		}
		if time.Since(t0) > 60*time.Second {
			fmt.Fprintln(os.Stderr, "daemon not healthy:", err)
			os.Exit(1)
		}
		time.Sleep(20 * time.Millisecond)
	}
	fmt.Printf("# healthy after %s ms\n", ms(time.Since(t0)))
	id := *reuse
	if id == "" {
		sess, err := c.SessionCreate(ctx, "perf", ws, "perf-1")
		if err != nil {
			panic(err)
		}
		id, _ = sess["id"].(string)
		if id == "" {
			if s, ok := sess["session"].(map[string]any); ok {
				id, _ = s["id"].(string)
			}
		}
	}
	fmt.Printf("# session %s\n", id)
	if *reuse != "" && *tool != "Bash" {
		// The calls read the file of the session's own workspace (a
		// file elsewhere would ask for permission).
		if info, err := c.SessionGet(ctx, id); err == nil && info.WorkspacePath != "" {
			p := filepath.Join(info.WorkspacePath, "big.txt")
			_ = os.WriteFile(p, []byte(content), 0o600)
			a, _ := json.Marshal(map[string]any{"file_path": p})
			st.mu.Lock()
			st.toolArgs = string(a)
			st.mu.Unlock()
		}
	}
	if _, err := c.SessionAttach(ctx, id, "controller"); err != nil {
		panic(err)
	}
	// A reused session is followed from its latest event (its stored
	// events would overflow the subscription's buffer).
	var after int64
	for *reuse != "" {
		page, err := c.EventsReplay(ctx, id, after, 1000)
		if err != nil {
			panic(err)
		}
		if len(page.Events) == 0 || page.Cursor <= after {
			break
		}
		after = page.Cursor
	}
	stream, err := c.Subscribe(ctx, id, after, 4096)
	if err != nil {
		panic(err)
	}
	// Events are counted by type for the whole run.
	evCount := map[string]int{}
	var evMu sync.Mutex
	done := make(chan time.Time, 16)
	var firstDelta time.Time // first message.delta of the current turn
	var started time.Time    // turn.started of the current turn
	// replayed: the events read are the run's own (a reused session's
	// stored events are replayed first and only counted).
	var replayed atomic.Bool
	var lastEvent atomic.Int64
	replayed.Store(true)
	go func() {
		for {
			env, ok := stream.Next(ctx)
			if !ok {
				return
			}
			lastEvent.Store(time.Now().UnixNano())
			if !replayed.Load() {
				continue
			}
			evMu.Lock()
			evCount[env.Type]++
			if env.Type == "message.delta" && firstDelta.IsZero() {
				firstDelta = time.Now()
			}
			if env.Type == "turn.started" && started.IsZero() {
				started = time.Now()
			}
			evMu.Unlock()
			if env.Type == "turn.completed" || env.Type == "turn.failed" {
				if env.Type == "turn.failed" {
					fmt.Fprintf(os.Stderr, "turn failed: %s\n", env.Payload)
				}
				done <- time.Now()
			}
		}
	}()

	for !replayed.Load() {
		time.Sleep(200 * time.Millisecond)
		if l := lastEvent.Load(); l != 0 && time.Since(time.Unix(0, l)) > 2*time.Second {
			replayed.Store(true)
		}
	}
	if *seedTurns > 0 {
		st.mu.Lock()
		st.tools = *seedTools
		st.mu.Unlock()
		t0 := time.Now()
		for t := 1; t <= *seedTurns; t++ {
			st.reset()
			for {
				_, err = c.TurnSubmit(ctx, id, fmt.Sprintf("seed turn %d", t), fmt.Sprintf("s%d-%d", t, runID))
				if err == nil || !strings.Contains(err.Error(), "-32002") {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			if err != nil {
				panic(err)
			}
			select {
			case <-done:
			case <-time.After(300 * time.Second):
				fmt.Fprintln(os.Stderr, "seed turn timed out")
				return
			}
		}
		st.mu.Lock()
		st.tools = *ntools
		st.mu.Unlock()
		items, _ := c.ConversationHistory(ctx, id)
		fmt.Printf("# seeded %d turns in %s s: %d items\n", *seedTurns, ms(time.Since(t0)/1000), len(items))
	}
	var ctxTimes []float64
	var ctxCPUms float64 // daemon CPU while the probes ran
	fmt.Println("turn\tpre_ms\ttool_gap_p50_ms\ttool_gap_max_ms\ttail_ms\ttotal_ms\treq_kb_last\tcpu_ms\tcpu_us_per_tok\trss_mb\tgoroutines")
	var pres []float64
	sqlCount(*pprof)
	lastSQL := ""
	for t := 1; t <= *turns; t++ {
		st.reset()
		evMu.Lock()
		firstDelta, started = time.Time{}, time.Time{}
		evMu.Unlock()
		cpu0, _ := procStat(pid)
		start := time.Now()
		var err error
		var sub any
		for {
			sub, err = c.TurnSubmit(ctx, id, fmt.Sprintf("perf turn %d: please do the work", t), fmt.Sprintf("k%d-%d", t, runID))
			if err == nil || !strings.Contains(err.Error(), "-32002") {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if err != nil {
			panic(err)
		}
		if t == 1 && *reuse != "" {
			fmt.Printf("# first submit: %v\n", sub)
		}
		var end time.Time
		select {
		case end = <-done:
		case <-time.After(300 * time.Second):
			fmt.Fprintln(os.Stderr, "turn timed out")
			return // the deferred stop ends the daemon
		}
		cpu1, rss := procStat(pid)
		if q := sqlCount(*pprof); q != "" {
			lastSQL = q
			fmt.Printf("# sql turn %d: %s", t, strings.SplitN(q, "\n", 2)[0]+"\n")
		}
		st.mu.Lock()
		reqT, ends, bytesL := st.reqTimes, st.endTimes, st.reqBytes
		st.mu.Unlock()
		evMu.Lock()
		fd, ts := firstDelta, started
		evMu.Unlock()
		if len(reqT) == 0 {
			// Live provider: the request is not seen; time to the
			// turn.started event and to the first streamed delta.
			fmt.Printf("%d\tlive\tturn.started %s ms\tfirst delta %s ms\ttotal %s ms\tcpu %d ms\n", t,
				ms(ts.Sub(start)), ms(fd.Sub(start)), ms(end.Sub(start)), (cpu1-cpu0)*10)
			continue
		}
		pre := reqT[0].Sub(start)
		pres = append(pres, float64(pre.Microseconds())/1000)
		var gaps []float64
		for i := 1; i < len(reqT) && i-1 < len(ends); i++ {
			gaps = append(gaps, float64(reqT[i].Sub(ends[i-1]).Microseconds())/1000)
		}
		sort.Float64s(gaps)
		p50, mx := 0.0, 0.0
		if len(gaps) > 0 {
			p50, mx = gaps[len(gaps)/2], gaps[len(gaps)-1]
		}
		tail := time.Duration(0)
		if len(ends) > 0 {
			tail = end.Sub(ends[len(ends)-1])
		}
		cpuMs := float64(cpu1-cpu0) * 10 // 100 Hz clock ticks
		perTok := 0.0
		if *tokens > 0 {
			perTok = cpuMs * 1000 / float64(*tokens+*ntools)
		}
		ctxCPU0, _ := procStat(pid)
		for i := 0; i < *ctxProbe; i++ {
			c0 := time.Now()
			if _, err := c.SessionContext(ctx, id); err != nil {
				fmt.Fprintln(os.Stderr, "session.context:", err)
				break
			}
			ctxTimes = append(ctxTimes, float64(time.Since(c0).Microseconds())/1000)
		}
		if *ctxProbe > 0 {
			c1, _ := procStat(pid)
			ctxCPUms += float64(c1-ctxCPU0) * 10
		}
		if t%*every == 0 || t == 1 || t == *turns {
			fmt.Printf("%d\t%s\t%.1f\t%.1f\t%s\t%s\t%d\t%.0f\t%.0f\t%.1f\t%d\n", t, ms(pre), p50, mx, ms(tail), ms(end.Sub(start)),
				bytesL[len(bytesL)-1]/1024, cpuMs, perTok, float64(rss)/1024, goroutines(*pprof))
		}
	}
	sort.Float64s(pres)
	if len(pres) > 0 {
		fmt.Printf("# pre-request ms: p50 %.1f p95 %.1f max %.1f\n", pres[len(pres)/2], pres[len(pres)*95/100], pres[len(pres)-1])
	}
	sort.Float64s(ctxTimes)
	if len(ctxTimes) > 0 {
		fmt.Printf("# session.context ms: p50 %.2f p90 %.2f max %.2f (n=%d), daemon CPU %.2f ms per call\n", ctxTimes[len(ctxTimes)/2], ctxTimes[len(ctxTimes)*9/10], ctxTimes[len(ctxTimes)-1], len(ctxTimes), ctxCPUms/float64(len(ctxTimes)))
	}
	if lastSQL != "" {
		fmt.Printf("# statements of the last turn:\n%s", lastSQL)
	}
	evMu.Lock()
	var keys []string
	for k := range evCount {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	fmt.Print("# events:")
	for _, k := range keys {
		fmt.Printf(" %s=%d", k, evCount[k])
	}
	fmt.Println()
	evMu.Unlock()
	if *idle > 0 {
		sqlCount(*pprof) // reset: count the idle period's statements only
		cpu0, _ := procStat(pid)
		time.Sleep(*idle)
		cpu1, rss := procStat(pid)
		fmt.Printf("# idle %s: cpu %d ms (%.2f%%), rss %.1f MB, goroutines %d\n", *idle, (cpu1-cpu0)*10,
			float64((cpu1-cpu0)*10)/float64(idle.Milliseconds())*100, float64(rss)/1024, goroutines(*pprof))
		if s := sqlCount(*pprof); s != "" {
			fmt.Printf("# statements while idle:\n%s", s)
		}
	}
}
