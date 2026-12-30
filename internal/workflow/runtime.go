package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/dop251/goja"

	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/jsrt"
)

// Limits of Claude Code 2.1.337.
const (
	// MaxAgents is the agent() calls of one run (roa).
	MaxAgents = 1000
	// SyncTimeout is how long a script may run without yielding (co).
	SyncTimeout = 30 * time.Second
	// maxPhases is the phases a run announces (ya).
	maxPhases = 1000
	// maxLogs is the log lines a run keeps for its output.
	maxLogs = 1000
)

// ErrAborted is the error of a stopped run.
const ErrAborted = "Workflow aborted"

// Concurrency is Claude Code's J$r: CLAUDE_CODE_WORKFLOW_MAX_CONCURRENT_AGENTS,
// else min(16, max(2, CPUs-2)).
func Concurrency() int {
	if v := strings.TrimSpace(envx.Get("CLAUDE_CODE_WORKFLOW_MAX_CONCURRENT_AGENTS")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= 256 {
			return n
		}
	}
	return min(16, max(2, runtime.NumCPU()-2))
}

// AgentRequest is one agent() call the runtime hands to the spawner.
type AgentRequest struct {
	RunID            string
	Index            int
	Label            string
	Phase            string
	PhaseIndex       int
	Prompt           string
	Schema           json.RawMessage
	Model            string
	Effort           string
	AgentType        string
	Isolation        string
	DisallowedTools  []string
	BashCommandClamp []string
	SharedHeadLength int
	StallMs          int
	// ContinueAgentID, on a resumed run, is the agent that an earlier
	// run started for this very call and that was cut off before its
	// result (the journal has its "started" and nothing after): the
	// spawner continues that agent's conversation in place of starting
	// a new one (Claude Code 2.1.352), with ResumedAgentNote as its
	// next message, and reports the same id through Started. A spawner
	// that no longer has the agent starts a new one.
	ContinueAgentID string
}

// AgentEvents are the spawner's reports while an agent runs.
type AgentEvents struct {
	// Started: the agent has its id (journal "started").
	Started func(agentID, model string)
	// Progress: the agent's running totals and its last tool.
	Progress func(tokens int64, toolCalls int, lastTool, lastToolSummary string)
	// Responding: the model began to answer the agent's request, so its
	// prompt prefix is cached for the agents that share it.
	Responding func()
}

// AgentOutcome is how an agent ended.
type AgentOutcome struct {
	AgentID    string
	Text       string
	Structured json.RawMessage
	Tokens     int64
	ToolCalls  int
	DurationMs int64
	ToolsUsed  []string
	// Skipped: the agent was skipped (agent() returns null).
	Skipped bool
	// ErrName is the name of the JavaScript error Err throws ("" = Error).
	ErrName string
	// APIError: the agent ended on an API error (agent() returns null and
	// the run logs "[label] failed: <APIError>").
	APIError string
	// Refused: that error is a refusal of the model's safeguards.
	Refused bool
	// Err is thrown into the script.
	Err error
}

// Spawner runs workflow agents.
type Spawner interface {
	RunAgent(ctx context.Context, req AgentRequest, ev AgentEvents) AgentOutcome
}

// PrefixKeyer is a Spawner that knows which agents send the same prompt
// prefix (see prefixGates); without it the options of the call decide.
type PrefixKeyer interface {
	// PrefixKey names the prefix of an agent's request; "" for an agent
	// that shares it with no other. Called on the script's loop, one
	// call at a time.
	PrefixKey(ctx context.Context, req AgentRequest) string
}

// Child is a workflow() target resolved by the host.
type Child struct {
	Name   string
	Script string
}

// Options configure a run.
type Options struct {
	RunID string
	// Args is the args JSON (nil: undefined).
	Args    json.RawMessage
	Spawner Spawner
	// OnProgress receives every progress row (called from the run's
	// goroutines, serially).
	OnProgress func(Progress)
	Journal    *Journal
	// SessionID is recorded in the journal's results.
	SessionID   string
	Concurrency int
	// BudgetTotal is budget.total (nil: null); Spent its spent().
	BudgetTotal *float64
	Spent       func() float64
	// SeedPhases are announced at the start (meta.phases).
	SeedPhases []string
	// DefaultModel is the model shown for agents without opts.model.
	DefaultModel string
	// Resolve looks up workflow(name) and workflow({scriptPath}).
	Resolve func(ctx context.Context, name, scriptPath string) (Child, error)
	// WithholdScript labels agents "agent N" (a run that does not share
	// its script).
	WithholdScript bool
	SyncTimeout    time.Duration
	// Control, when set, lets the host skip or restart running agents.
	Control *Control
}

// Result is the end of a run (Claude Code's D$r result).
type Result struct {
	// Value is the script's return value as JSON (nil: undefined).
	Value json.RawMessage
	// Error is set when the script threw ("Name: message").
	Error      string
	Logs       []string
	AgentCount int
	Failures   []string
	// Refused: the model's safeguards stopped one of the agents.
	Refused       bool `json:",omitempty"`
	JournalReplay string
	ToolsUsed     []string
	DurationMs    int64
}

// Progress is one progress row of a run (Claude Code's
// workflow_agent, workflow_phase and workflow_log data).
type Progress struct {
	Type       string `json:"type"`
	Index      int    `json:"index,omitempty"`
	Label      string `json:"label,omitempty"`
	PhaseIndex int    `json:"phaseIndex,omitempty"`
	PhaseTitle string `json:"phaseTitle,omitempty"`
	AgentID    string `json:"agentId,omitempty"`
	AgentType  string `json:"agentType,omitempty"`
	Isolation  string `json:"isolation,omitempty"`
	Model      string `json:"model,omitempty"`
	State      string `json:"state,omitempty"`
	StartedAt  int64  `json:"startedAt,omitempty"`
	QueuedAt   int64  `json:"queuedAt,omitempty"`
	Attempt    int    `json:"attempt,omitempty"`
	// LastAttemptReason is why the agent was restarted ("user-retry").
	LastAttemptReason string `json:"lastAttemptReason,omitempty"`
	LastToolName      string `json:"lastToolName,omitempty"`
	LastToolSummary   string `json:"lastToolSummary,omitempty"`
	PromptPreview     string `json:"promptPreview,omitempty"`
	PromptFramed      bool   `json:"promptFramed,omitempty"`
	LastProgressAt    int64  `json:"lastProgressAt,omitempty"`
	Tokens            int64  `json:"tokens,omitempty"`
	ToolCalls         int    `json:"toolCalls,omitempty"`
	DurationMs        int64  `json:"durationMs,omitempty"`
	ResultPreview     string `json:"resultPreview,omitempty"`
	Cached            bool   `json:"cached,omitempty"`
	Skipped           bool   `json:"skipped,omitempty"`
	Blocked           bool   `json:"blocked,omitempty"`
	Error             string `json:"error,omitempty"`
	// workflow_phase
	Title string `json:"title,omitempty"`
	Kind  string `json:"kind,omitempty"`
	// workflow_log
	Message string `json:"message,omitempty"`
}

// slot is the cache-key chain of the code running now (Claude Code's
// AsyncLocalStorage store): the root, or a parallel/pipeline slot.
type slot struct{ prev string }

type phaseInfo struct {
	index     int
	kind      string
	announced bool
	title     string
}

// realm is one run: the VM, its event loop and the run's state. Every
// field is touched on the loop goroutine only, except where noted.
type realm struct {
	// yielded: the script's first synchronous stretch has returned;
	// starting: the script's first run, with the promise jobs it queues,
	// is still on the VM.
	yielded, starting atomic.Bool
	ctx               context.Context
	cancel            context.CancelFunc
	opts              Options
	vm                *goja.Runtime
	loop              *jsrt.Loop
	start             time.Time

	root *slot
	cur  *slot

	replay   *Replay
	live     bool
	hits     int
	miss     *FirstMiss
	agents   int
	capHit   bool
	phases   map[string]*phaseInfo
	phaseN   int
	phaseCur string
	lastSeed string

	mu        sync.Mutex // guards logs, failures, tools, progress emission
	logs      []string
	failures  []string
	refused   bool // the safeguards stopped one of the agents
	toolsUsed map[string]bool
	toolOrder []string

	childN    int
	childSeen map[string]int

	slots    *slots
	prefix   prefixGates
	timers   map[int64]*time.Timer
	timerSeq int64
	pending  sync.WaitGroup
	syncTO   time.Duration
}

type tracker struct{ r *realm }

func (t tracker) Grab() any { return t.r.cur }
func (t tracker) Resumed(o any) {
	s, _ := o.(*slot)
	t.r.cur = s
}
func (t tracker) Exited() { t.r.cur = nil }

func (r *realm) store() *slot {
	if r.cur != nil {
		return r.cur
	}
	return r.root
}

// Run runs a script body (the text after its meta statement).
func Run(ctx context.Context, body string, opts Options) Result {
	r := &realm{opts: opts, start: time.Now(), root: &slot{},
		phases: map[string]*phaseInfo{}, toolsUsed: map[string]bool{}, timers: map[int64]*time.Timer{}}
	r.ctx, r.cancel = context.WithCancel(ctx)
	defer r.cancel()
	n := opts.Concurrency
	if n <= 0 {
		n = Concurrency()
	}
	r.slots = &slots{free: n}
	r.syncTO = opts.SyncTimeout
	if r.syncTO <= 0 {
		r.syncTO = SyncTimeout
	}
	if opts.Journal != nil {
		rep, err := opts.Journal.Load()
		if err == nil {
			r.replay = rep
		}
	}
	res := r.run(body)
	r.cancel()
	r.pending.Wait()
	res.DurationMs = time.Since(r.start).Milliseconds()
	r.mu.Lock()
	res.Logs = append([]string(nil), r.logs...)
	res.Failures, res.Refused = append([]string(nil), r.failures...), r.refused
	res.ToolsUsed = append([]string(nil), r.toolOrder...)
	r.mu.Unlock()
	res.AgentCount = r.agents
	res.JournalReplay = r.replaySummary()
	return res
}

func (r *realm) replaySummary() string {
	recorded := 0
	if r.replay != nil {
		recorded = len(r.replay.Results)
	}
	return ResumeSummary(r.hits, recorded, r.miss)
}

// guard runs f on the VM under the sync-timeout watchdog.
func (r *realm) guard(f func() error) error { return r.loop.Guard(r.syncTO, f) }

// timeoutMessage is Claude Code 2.1.358's failure of a script that runs
// on without returning to the host (live, `while(true){}`,
// tests/parity/told/auto-workflow-runs), and of one that returned once
// and then keeps queueing promise jobs (live, `while(true){ await null
// }` on line 2): "… without yielding" and three stack lines, "at value
// (evalmachine.<anonymous>:11:30)", the script's place "at <anonymous>
// (workflow.js:2:20)" and "at <anonymous> (evalmachine.<anonymous>:1:42)".
// sxh gives the two lines of the host and leaves the script's place out:
// its engine, stopped among promise jobs, knows only where the script's
// wrapper starts.
func (r *realm) timeoutMessage() string {
	msg := fmt.Sprintf("Error: Script execution timed out after %dms", r.syncTO.Milliseconds())
	if !r.yielded.Load() || !r.starting.Load() {
		return msg
	}
	return msg + " without yielding\n    at value (evalmachine.<anonymous>:11:30)\n    at <anonymous> (evalmachine.<anonymous>:1:42)"
}

func (r *realm) run(body string) Result {
	vm := goja.New()
	r.vm = vm
	r.loop = jsrt.NewLoop(r.ctx, vm, 256)
	vm.SetAsyncContextTracker(tracker{r})
	vm.SetMaxCallStackSize(10000)
	if _, err := vm.RunString(dateShim); err != nil {
		return Result{Error: "Error: " + err.Error()}
	}
	h := r.hooks()
	pf, err := vm.RunString(prelude)
	if err != nil {
		return Result{Error: "Error: " + err.Error()}
	}
	fn, _ := goja.AssertFunction(pf)
	if _, err := fn(goja.Undefined(), h); err != nil {
		return Result{Error: "Error: " + err.Error()}
	}
	for _, p := range r.opts.SeedPhases {
		r.announce(p, "")
	}
	_ = vm.Set(yieldedHook, func() { r.yielded.Store(true) })
	prg, err := goja.Compile(scriptFile, wrapBody(body), true)
	if err != nil {
		return Result{Error: "SyntaxError: " + syntaxMessage(err)}
	}
	var pv goja.Value
	r.starting.Store(true)
	err = r.guard(func() error {
		var e error
		pv, e = vm.RunProgram(prg)
		return e
	})
	if err != nil {
		return r.failed(err)
	}
	r.starting.Store(false)
	p, ok := pv.Export().(*goja.Promise)
	if !ok {
		return Result{Error: "Error: the script did not start"}
	}
	if err := r.loop.Await(p, r.syncTO); err != nil {
		if r.ctx.Err() != nil && errors.Is(err, r.ctx.Err()) {
			return Result{Error: "Error: " + ErrAborted}
		}
		return r.failed(err)
	}
	if p.State() == goja.PromiseStateRejected {
		return Result{Error: r.errorText(p.Result())}
	}
	v := p.Result()
	if v == nil || goja.IsUndefined(v) {
		return Result{}
	}
	if _, isFn := goja.AssertFunction(v); isFn {
		return Result{Error: "Error: workflow result cannot be a function"}
	}
	s, err := r.stringify(v)
	if err != nil {
		return Result{Error: r.errorText(errValue(vm, err))}
	}
	if s == "" {
		return Result{}
	}
	return Result{Value: json.RawMessage(s)}
}

func errValue(vm *goja.Runtime, err error) goja.Value { return jsrt.ErrValue(vm, err) }

func (r *realm) failed(err error) Result {
	var ie *goja.InterruptedError
	if errors.As(err, &ie) {
		return Result{Error: r.timeoutMessage()}
	}
	var ex *goja.Exception
	if errors.As(err, &ex) {
		return Result{Error: r.errorText(ex.Value())}
	}
	return Result{Error: "Error: " + err.Error()}
}

// errorText is Claude Code's ir: "Name: message" and up to five stack
// lines.
func (r *realm) errorText(v goja.Value) string { return stackAsClaudeCode(jsrt.ErrorText(v)) }

// scriptFile is the name a workflow's script runs under.
const scriptFile = "workflow.js"

var (
	stackFrameRE = regexp.MustCompile(`^\s*at (?:(\S+) \()?(\S+?):(\d+):(\d+)\(\d+\)\)?$`)
	// wrapperColumn is where Claude Code 2.1.358's wrapper calls the
	// script's body, and wrapperCaller the frame under it (live).
	wrapperColumn = "1271"
	wrapperCaller = "    at runInContext (native)"
)

// stackAsClaudeCode writes the stack lines of an error text the way
// Claude Code 2.1.358's engine does (live,
// tests/parity/told/auto-workflow-runs: `throw new Error('zwr boom')` on
// line 2 reads "    at <anonymous> (workflow.js:2:7)", "    at
// workflow.js:4:1271", "    at runInContext (native)"). An error the
// harness raised (parallel('nope'), an unknown agent type) has no stack
// lines there, so the lines are dropped when the first frame is not the
// script's. Columns inside a line are the engine's and can differ.
func stackAsClaudeCode(text string) string {
	lines := strings.Split(text, "\n")
	out := []string{lines[0]}
	type frame struct{ fn, file, line, col string }
	var frames []frame
	for _, l := range lines[1:] {
		m := stackFrameRE.FindStringSubmatch(l)
		if m == nil {
			if strings.HasPrefix(strings.TrimLeft(l, " \t"), "at ") {
				frames = append(frames, frame{file: "?"})
				continue
			}
			out = append(out, l) // a message of several lines
			continue
		}
		frames = append(frames, frame{m[1], m[2], m[3], m[4]})
	}
	if len(frames) == 0 || frames[0].file != scriptFile {
		return strings.Join(out, "\n")
	}
	last := -1
	for i, f := range frames {
		if f.file == scriptFile {
			last = i
		}
	}
	for i, f := range frames {
		switch {
		case f.file != scriptFile:
			continue
		case i == last && i > 0 && f.fn == "":
			out = append(out, "    at "+scriptFile+":"+f.line+":"+wrapperColumn, wrapperCaller)
		case f.fn == "":
			out = append(out, "    at <anonymous> ("+scriptFile+":"+f.line+":"+f.col+")")
		default:
			out = append(out, "    at "+f.fn+" ("+scriptFile+":"+f.line+":"+f.col+")")
		}
	}
	return strings.Join(out, "\n")
}

func syntaxMessage(err error) string { return jsrt.SyntaxMessage(err) }

func (r *realm) stringify(v goja.Value) (string, error) {
	var out string
	err := r.guard(func() error {
		var e error
		out, e = jsrt.Stringify(r.vm, v)
		return e
	})
	return out, err
}

func (r *realm) parse(s string) (goja.Value, error) { return jsrt.Parse(r.vm, s) }

// post queues fn on the loop (from any goroutine).
func (r *realm) post(fn func()) { r.loop.Post(fn) }

// emit sends a progress row.
func (r *realm) emit(p Progress) {
	if p.Type == "workflow_log" {
		r.mu.Lock()
		if len(r.logs) < maxLogs {
			r.logs = append(r.logs, p.Message)
		}
		r.mu.Unlock()
	}
	if r.opts.OnProgress != nil {
		r.mu.Lock()
		r.opts.OnProgress(p)
		r.mu.Unlock()
	}
}

func (r *realm) log(msg string) { r.emit(Progress{Type: "workflow_log", Message: msg}) }

// fail records a failure (Claude Code's xt), logging it when log.
func (r *realm) fail(msg string, log bool) {
	r.mu.Lock()
	r.failures = append(r.failures, msg)
	r.mu.Unlock()
	if log {
		r.log(msg)
	}
}

// do settles a promise, keeping an uncatchable error for the loop.
func (r *realm) do(f func(any) error, v any) { r.loop.Settle(f, v) }

func (r *realm) jsError(name, msg string) *goja.Object {
	ctor := r.vm.Get("Error")
	o, err := r.vm.New(ctor, r.vm.ToValue(msg))
	if err != nil {
		o = r.vm.NewObject()
		_ = o.Set("message", msg)
	}
	if name != "" && name != "Error" {
		_ = o.Set("name", name)
	}
	return o
}

func (r *realm) throw(name, msg string) {
	panic(r.vm.ToValue(r.jsError(name, msg)))
}

const capMessage = "Workflow agent() call cap reached (1000). This usually means a loop using budget.remaining() never terminates because no token budget was set — remaining() returns Infinity when budget.total is null. Add a hard iteration cap to the loop, or pass a token budget."

// checkCaps is Claude Code's No() and ro(): it returns the error to
// throw, if any.
func (r *realm) checkCaps() *goja.Object {
	if r.agents >= MaxAgents {
		r.capHit = true
		return r.jsError("WorkflowAgentCapError", capMessage)
	}
	if t := r.opts.BudgetTotal; t != nil && *t > 0 && r.opts.Spent != nil {
		if s := r.opts.Spent(); s >= *t {
			return r.jsError("WorkflowBudgetExceededError", fmt.Sprintf("Workflow token budget exceeded (%s / %s output tokens). Stopping further agent() calls. In-flight agents will complete; their results are preserved.", groupThousands(s), groupThousands(*t)))
		}
	}
	return nil
}

func groupThousands(f float64) string {
	s := strconv.FormatFloat(f, 'f', -1, 64)
	intPart, frac, _ := strings.Cut(s, ".")
	neg := strings.HasPrefix(intPart, "-")
	intPart = strings.TrimPrefix(intPart, "-")
	var b strings.Builder
	for i, c := range intPart {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	out := b.String()
	if frac != "" {
		if len(frac) > 3 {
			frac = frac[:3]
		}
		out += "." + frac
	}
	if neg {
		out = "-" + out
	}
	return out
}

// announce gives a phase its index and emits it once (Claude Code's Ho).
func (r *realm) announce(title, kind string) int {
	p := r.phases[title]
	if p == nil {
		r.phaseN++
		p = &phaseInfo{index: r.phaseN, kind: kind, title: title}
		r.phases[title] = p
	}
	if !p.announced {
		p.announced = true
		r.emit(Progress{Type: "workflow_phase", Index: p.index, Title: title, Kind: p.kind})
	}
	return p.index
}

func (r *realm) hooks() *goja.Object {
	vm := r.vm
	h := vm.NewObject()
	set := func(k string, v any) { _ = h.Set(k, v) }
	set("log", func(m string) { r.log(m) })
	set("phase", func(t string) {
		r.phaseCur = t
		if _, ok := r.phases[t]; !ok && r.phaseN >= maxPhases {
			if r.lastSeed != "" {
				delete(r.phases, r.lastSeed)
				r.phaseN--
			}
			r.announce(t, "")
			r.lastSeed = t
			return
		}
		r.announce(t, "")
	})
	set("fail", func(msg string, log bool) { r.fail(msg, log) })
	set("checkCaps", func() {
		if e := r.checkCaps(); e != nil {
			panic(vm.ToValue(e))
		}
	})
	if r.opts.BudgetTotal != nil {
		set("budgetTotal", *r.opts.BudgetTotal)
	} else {
		set("budgetTotal", goja.Null())
	}
	set("spent", func() float64 {
		if r.opts.Spent == nil {
			return 0
		}
		return r.opts.Spent()
	})
	if len(r.opts.Args) > 0 {
		set("args", string(r.opts.Args))
	} else {
		set("args", goja.Undefined())
	}
	set("fork", func(kind string) *goja.Object { return r.fork(kind) })
	set("agent", func(call goja.FunctionCall) goja.Value { return r.agentCall(call) })
	set("setTimeout", func(call goja.FunctionCall) goja.Value {
		fn, ok := goja.AssertFunction(call.Argument(0))
		ms := call.Argument(1).ToInteger()
		if ms < 1 {
			ms = 1
		}
		r.timerSeq++
		id := r.timerSeq
		if !ok || r.ctx.Err() != nil {
			return vm.ToValue(0)
		}
		ctxSlot := r.cur
		r.timers[id] = time.AfterFunc(time.Duration(ms)*time.Millisecond, func() {
			r.post(func() {
				if _, live := r.timers[id]; !live {
					return
				}
				delete(r.timers, id)
				saved := r.cur
				r.cur = ctxSlot
				if _, err := fn(goja.Undefined()); err != nil {
					var ie *goja.InterruptedError
					if errors.As(err, &ie) {
						r.loop.Fail(err)
					}
				}
				r.cur = saved
			})
		})
		return vm.ToValue(id)
	})
	set("clearTimeout", func(id int64) {
		if t, ok := r.timers[id]; ok {
			t.Stop()
			delete(r.timers, id)
		}
	})
	set("reservePhase", func(name string) string {
		r.childN++
		if r.childSeen == nil {
			r.childSeen = map[string]int{}
		}
		r.childSeen[name]++
		g := "▸ " + name
		if n := r.childSeen[name]; n > 1 {
			g += fmt.Sprintf(" #%d", n)
		}
		p := r.phases[g]
		if p == nil {
			r.phaseN++
			r.phases[g] = &phaseInfo{index: r.phaseN, kind: "child", title: g}
		}
		return g
	})
	set("loadChild", func(call goja.FunctionCall) goja.Value { return r.loadChild(call.Argument(0)) })
	return h
}

// fork is Claude Code's ho: the cache-key fork of parallel() and
// pipeline().
func (r *realm) fork(kind string) *goja.Object {
	vm := r.vm
	b := r.store()
	j := b.prev
	b.prev = forkHash(j, kind)
	var slots []*slot
	o := vm.NewObject()
	_ = o.Set("inSlot", func(call goja.FunctionCall) goja.Value {
		i := int(call.Argument(0).ToInteger())
		fn, _ := goja.AssertFunction(call.Argument(1))
		s := &slot{prev: slotHash(j, kind, i)}
		for len(slots) <= i {
			slots = append(slots, nil)
		}
		slots[i] = s
		saved := r.cur
		r.cur = s
		defer func() { r.cur = saved }()
		v, err := fn(goja.Undefined())
		if err != nil {
			panic(err)
		}
		return v
	})
	_ = o.Set("join", func() {
		prevs := make([]string, len(slots))
		for i, s := range slots {
			if s != nil {
				prevs[i] = s.prev
			}
		}
		b.prev = joinHash(b.prev, kind, prevs)
	})
	return o
}

// truncateJS cuts s to n characters.
func truncateJS(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

func collapseSpaces(s string) string { return strings.Join(strings.Fields(s), " ") }

// LabelOf is Claude Code's Xna: s cut to n characters, its whitespace
// runs collapsed.
func LabelOf(s string, n int) string { return collapseSpaces(truncateJS(s, n)) }

// Preview is Claude Code's Gt and Qna: the trimmed text, cut to 400
// characters with an ellipsis.
func Preview(s string) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > 400 {
		return string([]rune(s)[:400]) + "…"
	}
	return s
}

func previewJSON(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return Preview(s)
	}
	return Preview(string(raw))
}

func optString(o *goja.Object, k string) string {
	if o == nil {
		return ""
	}
	v := o.Get(k)
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return ""
	}
	return v.String()
}

func optStrings(vm *goja.Runtime, o *goja.Object, k string) []string {
	if o == nil {
		return nil
	}
	v := o.Get(k)
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return nil
	}
	var out []string
	_ = vm.ExportTo(v, &out)
	return out
}

func (r *realm) model(m string) string {
	if m != "" {
		return m
	}
	if v := envx.Get("CLAUDE_CODE_WORKFLOW_SUBAGENT_MODEL"); v != "" {
		return v
	}
	return r.opts.DefaultModel
}

// agentCall is agent() (Claude Code's ai): the cache key, the journal
// and the spawn.
func (r *realm) agentCall(call goja.FunctionCall) goja.Value {
	vm := r.vm
	prompt := call.Argument(0).String()
	canonOpts := call.Argument(1).String()
	o, _ := call.Argument(2).(*goja.Object)
	p, resolve, reject := vm.NewPromise()
	ret := vm.ToValue(p)
	ctxSlot := r.store()
	if e := r.checkCaps(); e != nil {
		r.do(reject, e)
		return ret
	}
	req := AgentRequest{RunID: r.opts.RunID, Prompt: prompt,
		Model: optString(o, "model"), Effort: optString(o, "effort"), AgentType: optString(o, "agentType"),
		Isolation:       optString(o, "isolation"),
		DisallowedTools: optStrings(vm, o, "disallowedTools"), BashCommandClamp: optStrings(vm, o, "bashCommandClamp")}
	if s := optString(o, "schema"); s != "" {
		req.Schema = json.RawMessage(s)
	}
	if o != nil {
		if v := o.Get("sharedHeadLength"); v != nil && !goja.IsUndefined(v) {
			req.SharedHeadLength = int(v.ToInteger())
		}
		if v := o.Get("stallMs"); v != nil && !goja.IsUndefined(v) {
			req.StallMs = int(v.ToInteger())
		}
	}
	if req.Isolation == "remote" {
		r.do(reject, r.jsError("Error", "agent({isolation:'remote'}) is not available in this build"))
		return ret
	}
	r.agents++
	idx := r.agents
	req.Index = idx
	head := []rune(prompt)
	body := prompt
	if req.SharedHeadLength > 0 && req.SharedHeadLength < len(head) {
		if t := string(head[req.SharedHeadLength:]); strings.TrimSpace(t) != "" {
			body = t
		}
	}
	switch label := optString(o, "label"); {
	case label != "":
		req.Label = LabelOf(label, 400)
	case r.opts.WithholdScript:
		req.Label = fmt.Sprintf("agent %d", idx)
	default:
		req.Label = LabelOf(body, 60)
	}
	req.Phase = optString(o, "phase")
	if req.Phase == "" {
		req.Phase = r.phaseCur
	}
	if req.Phase != "" {
		req.PhaseIndex = r.announce(req.Phase, "")
	}
	preview := Preview(body)
	model := r.model(req.Model)

	key := CacheKey(prompt, canonOpts, ctxSlot.prev)
	ctxSlot.prev = key
	rep := r.replay
	if !r.live && rep != nil {
		if e, ok := rep.Results[key]; ok {
			r.hits++
			agentID := ""
			if e.AgentID != nil {
				agentID = *e.AgentID
			}
			if rep.Replaced[key] {
				ctxSlot.prev = replacedHash(key, agentID)
			}
			r.addTools(e.ToolsUsed)
			now := time.Now().UnixMilli()
			r.emit(Progress{Type: "workflow_agent", Index: idx, Label: req.Label, PhaseIndex: req.PhaseIndex, PhaseTitle: req.Phase,
				AgentID: agentID, Model: model, State: "done", StartedAt: now, LastProgressAt: now, Cached: true,
				ResultPreview: previewJSON(e.Result), PromptPreview: preview})
			v, err := r.parse(string(e.Result))
			if err != nil {
				v = goja.Null()
			}
			r.do(resolve, v)
			return ret
		}
	}
	replaced := false
	if rep != nil {
		started := rep.Started[key]
		keep := !r.live && len(started) > 0 && !rep.Failed[key] && !rep.Demoted[key]
		if !keep && !r.live {
			r.live = true
			r.miss = &FirstMiss{Index: idx, Failed: rep.Failed[key]}
			if s := r.replaySummary(); s != "" {
				r.log(s)
			}
		}
		_, had := rep.Results[key]
		replaced = had || rep.Demoted[key] || rep.Failed[key]
		if n := len(started); n > 0 && !replaced && started[n-1].AgentID != nil {
			req.ContinueAgentID = *started[n-1].AgentID
		}
	} else if !r.live {
		r.live = true
	}
	// Asked before the row: what the host looks up for it would come
	// between the rows of agents that are called together.
	prefix := r.prefixKey(req)
	queuedAt := time.Now().UnixMilli()
	r.emit(Progress{Type: "workflow_agent", Index: idx, Label: req.Label, PhaseIndex: req.PhaseIndex, PhaseTitle: req.Phase,
		AgentType: req.AgentType, Isolation: isolationShown(req.Isolation), Model: model, State: "start",
		QueuedAt: queuedAt, PromptPreview: preview, LastProgressAt: queuedAt})

	// The place in the queue is taken here, on the loop: agents start in
	// the order of their calls.
	st := &agentStart{}
	begun := func() {
		st.at = time.Now().UnixMilli()
		if st.gate, st.open = r.prefix.join(prefix); st.gate == nil {
			r.emitBegun(req, model, preview, queuedAt, st.at)
		}
	}
	turn := r.slots.take(begun)
	r.pending.Add(1)
	go func() {
		defer r.pending.Done()
		out, agentID, startedOK := r.runAgent(req, model, preview, queuedAt, key, turn, st)
		r.post(func() {
			r.settle(req, out, agentID, startedOK, key, replaced, ctxSlot, resolve, reject, model, preview, queuedAt)
		})
	}()
	return ret
}

func isolationShown(s string) string {
	if s == "worktree" || s == "remote" {
		return s
	}
	return ""
}

func (r *realm) addTools(names []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, n := range names {
		if n != "" && !r.toolsUsed[n] {
			r.toolsUsed[n] = true
			r.toolOrder = append(r.toolOrder, n)
		}
	}
}

// agentStart is how an agent that got its slot starts: when, and what
// it waits for (gate) or opens for the agents behind it (open).
type agentStart struct {
	at   int64
	gate <-chan struct{}
	open func()
}

// emitBegun shows an agent as begun before the spawner made its session.
// An isolated one stays queued until its worktree is there (Claude Code
// 2.1.358, live).
func (r *realm) emitBegun(req AgentRequest, model, preview string, queuedAt, startedAt int64) {
	if req.Isolation != "" {
		return
	}
	r.emit(Progress{Type: "workflow_agent", Index: req.Index, Label: req.Label, PhaseIndex: req.PhaseIndex, PhaseTitle: req.Phase,
		AgentType: req.AgentType, Model: model, State: "start", StartedAt: startedAt, QueuedAt: queuedAt, Attempt: 1,
		PromptPreview: preview, PromptFramed: true, LastProgressAt: time.Now().UnixMilli()})
}

func (r *realm) prefixKey(req AgentRequest) string {
	if req.Isolation != "" {
		return ""
	}
	if k, ok := r.opts.Spawner.(PrefixKeyer); ok {
		return k.PrefixKey(r.ctx, req)
	}
	return PrefixKey(req, r.model(req.Model))
}

// runAgent waits for a concurrency slot, then for the agent that warms
// the prompt cache, and runs the agent (off the loop).
func (r *realm) runAgent(req AgentRequest, model, preview string, queuedAt int64, key string, turn *slotTurn, st *agentStart) (AgentOutcome, string, bool) {
	defer r.slots.release(turn)
	select {
	case <-turn.ready:
	case <-r.ctx.Done():
		return AgentOutcome{Err: errors.New(ErrAborted)}, "", false
	}
	if st.gate != nil {
		select {
		case <-st.gate:
		case <-r.ctx.Done():
			return AgentOutcome{Err: errors.New(ErrAborted)}, "", false
		}
		r.emitBegun(req, model, preview, queuedAt, st.at)
	}
	defer st.open()
	var retries []string
	for attempt := 1; ; attempt++ {
		if attempt > 1 {
			req.ContinueAgentID = "" // a retry the user asked for starts over
		}
		out, agentID, started, cause, startedAt := r.runAttempt(req, model, preview, queuedAt, key, attempt, retries, st)
		if !errors.Is(cause, errUserRetry) || r.ctx.Err() != nil {
			return out, agentID, started
		}
		retries = append(retries, "user-retry")
		secs := (time.Now().UnixMilli() - startedAt + 500) / 1000
		if len(retries) > MaxUserRetries {
			out = AgentOutcome{AgentID: agentID, Err: fmt.Errorf("agent abandoned: user requested retry on all %d attempts", len(retries))}
			r.emit(Progress{Type: "workflow_agent", Index: req.Index, Label: req.Label, PhaseIndex: req.PhaseIndex, PhaseTitle: req.Phase,
				AgentID: agentID, AgentType: req.AgentType, Isolation: isolationShown(req.Isolation), Model: model, State: "error",
				StartedAt: startedAt, QueuedAt: queuedAt, Attempt: attempt, LastAttemptReason: "user-retry", PromptPreview: preview,
				PromptFramed: true, LastProgressAt: time.Now().UnixMilli(), Error: out.Err.Error()})
			return out, agentID, started
		}
		r.log(fmt.Sprintf("[stall] agent %q retry requested by user after %ds \u2014 retrying (%d/%d)", req.Label, secs, len(retries), MaxUserRetries))
	}
}

// runAttempt runs one attempt of an agent() call; cause is why the
// host stopped it (errUserSkip, errUserRetry), if it did.
func (r *realm) runAttempt(req AgentRequest, model, preview string, queuedAt int64, key string, attempt int, retries []string, st *agentStart) (AgentOutcome, string, bool, error, int64) {
	actx, acancel := context.WithCancelCause(r.ctx)
	defer acancel(nil)
	reason := ""
	if len(retries) > 0 {
		reason = retries[len(retries)-1]
	}
	startedAt := st.at
	if attempt > 1 {
		startedAt = time.Now().UnixMilli()
	}
	var agentID string
	var mu sync.Mutex
	var tokens int64
	var calls int
	var lastTool, lastSummary string
	started := false
	row := func(state string) Progress {
		mu.Lock()
		defer mu.Unlock()
		return Progress{Type: "workflow_agent", Index: req.Index, Label: req.Label, PhaseIndex: req.PhaseIndex, PhaseTitle: req.Phase,
			AgentID: agentID, AgentType: req.AgentType, Isolation: isolationShown(req.Isolation), Model: model, State: state,
			StartedAt: startedAt, QueuedAt: queuedAt, Attempt: attempt, LastAttemptReason: reason, LastToolName: lastTool, LastToolSummary: lastSummary,
			PromptPreview: preview, PromptFramed: true, LastProgressAt: time.Now().UnixMilli(), Tokens: tokens, ToolCalls: calls}
	}
	ev := AgentEvents{
		Started: func(id, m string) {
			mu.Lock()
			agentID, started = id, true
			if m != "" {
				model = m
			}
			mu.Unlock()
			_ = r.opts.Journal.Append(JournalEntry{Type: "started", Key: key, AgentID: strp(id), Label: req.Label, Phase: req.Phase})
			r.opts.Control.add(id, acancel)
			r.emit(row("start"))
		},
		Progress: func(t int64, c int, tool, summary string) {
			mu.Lock()
			tokens, calls = t, c
			if tool != "" {
				lastTool, lastSummary = tool, summary
			}
			mu.Unlock()
			r.emit(row("progress"))
		},
		Responding: st.open,
	}
	out := r.opts.Spawner.RunAgent(actx, req, ev)
	cause := context.Cause(actx)
	if r.ctx.Err() != nil || !(errors.Is(cause, errUserSkip) || errors.Is(cause, errUserRetry)) {
		cause = nil
	}
	mu.Lock()
	r.opts.Control.remove(agentID)
	if out.AgentID != "" {
		r.opts.Control.remove(out.AgentID)
	}
	if out.AgentID == "" {
		out.AgentID = agentID
	}
	if out.Tokens == 0 {
		out.Tokens = tokens
	}
	if out.ToolCalls == 0 {
		out.ToolCalls = calls
	}
	agentID = out.AgentID
	tokens, calls = out.Tokens, out.ToolCalls
	mu.Unlock()
	if out.DurationMs == 0 {
		out.DurationMs = time.Now().UnixMilli() - startedAt
	}
	p := row("done")
	p.DurationMs = out.DurationMs
	if !started && req.Isolation != "" {
		// Its worktree could not be made: it never began.
		p.StartedAt, p.Attempt, p.DurationMs, p.PromptFramed, p.AgentType, p.Isolation = 0, 0, 0, false, "", ""
	}
	if errors.Is(cause, errUserSkip) {
		out = AgentOutcome{AgentID: out.AgentID, Tokens: out.Tokens, ToolCalls: out.ToolCalls, DurationMs: out.DurationMs, ToolsUsed: out.ToolsUsed, Skipped: true}
	}
	if errors.Is(cause, errUserRetry) {
		p.State, p.Error = "error", "retry requested by user"
		r.emit(p)
		return out, agentID, started, cause, startedAt
	}
	switch {
	case r.ctx.Err() != nil:
		return out, agentID, started, nil, startedAt
	case out.Skipped:
		p.State, p.Error, p.Skipped = "error", "skipped", true
	case out.Err != nil:
		p.State, p.Error = "error", out.Err.Error()
	case out.APIError != "":
		p.State, p.Error = "error", out.APIError
	case len(req.Schema) > 0:
		p.ResultPreview = previewJSON(out.Structured)
	default:
		p.ResultPreview = Preview(out.Text)
	}
	r.emit(p)
	return out, agentID, started, nil, startedAt
}

// settle ends an agent() call on the loop (Claude Code's Kt and the
// schema check).
func (r *realm) settle(req AgentRequest, out AgentOutcome, agentID string, started bool, key string, replaced bool,
	ctxSlot *slot, resolve, reject func(any) error, model, preview string, queuedAt int64) {
	if r.ctx.Err() != nil {
		return
	}
	r.addTools(out.ToolsUsed)
	failed := func() {
		_ = r.opts.Journal.Append(JournalEntry{Type: "failed", Key: key, AgentID: strp(agentID)})
	}
	if out.Err != nil {
		failed()
		name := out.ErrName
		if name == "" {
			name = "Error"
		}
		r.do(reject, r.jsError(name, out.Err.Error()))
		return
	}
	if out.Skipped {
		failed()
		r.do(resolve, goja.Null())
		return
	}
	if out.APIError != "" {
		r.mu.Lock()
		r.refused = r.refused || out.Refused
		r.mu.Unlock()
		r.fail(fmt.Sprintf("[%s] failed: %s", req.Label, out.APIError), true)
		failed()
		r.do(resolve, goja.Null())
		return
	}
	var raw string
	if len(req.Schema) > 0 {
		if len(out.Structured) == 0 {
			failed()
			r.do(reject, r.jsError("Error", "agent({schema}): subagent completed without calling StructuredOutput (after in-conversation nudge)"))
			return
		}
		raw = string(out.Structured)
	} else {
		b, _ := marshalJS(out.Text)
		raw = string(b)
	}
	v, err := r.parse(raw)
	if err != nil {
		failed()
		r.do(reject, r.jsError("Error", err.Error()))
		return
	}
	f := false
	_ = r.opts.Journal.Append(JournalEntry{Type: "result", Key: key, AgentID: strp(agentID), Result: json.RawMessage(raw),
		RemoteControlDeviceReport: &f, ToolsUsed: out.ToolsUsed, SessionID: r.opts.SessionID})
	if replaced && ctxSlot.prev == key {
		ctxSlot.prev = replacedHash(key, agentID)
	}
	r.do(resolve, v)
}

// loadChild is workflow(): it resolves the child off the loop, then
// compiles it on the loop.
func (r *realm) loadChild(ref goja.Value) goja.Value {
	vm := r.vm
	p, resolve, reject := vm.NewPromise()
	name, path := "", ""
	switch {
	case ref != nil && ref.ExportType() != nil && ref.ExportType().Kind().String() == "string":
		name = ref.String()
	default:
		if o, ok := ref.(*goja.Object); ok {
			if v := o.Get("scriptPath"); v != nil {
				if _, isStr := v.Export().(string); isStr {
					path = v.String()
				}
			}
		}
		if path == "" {
			r.do(reject, vm.NewTypeError("workflow() expects a workflow name (string) or {scriptPath: string}"))
			return vm.ToValue(p)
		}
	}
	if r.opts.Resolve == nil {
		r.do(reject, r.jsError("Error", "workflow() can't be used in this session. Start the agents with agent()."))
		return vm.ToValue(p)
	}
	r.pending.Add(1)
	go func() {
		defer r.pending.Done()
		c, err := r.opts.Resolve(r.ctx, name, path)
		r.post(func() {
			if err != nil {
				r.do(reject, r.jsError("Error", err.Error()))
				return
			}
			fn, cerr := vm.RunString(wrapChild(c.Script))
			if cerr != nil {
				what := fmt.Sprintf("workflow('%s')", name)
				if path != "" {
					what = fmt.Sprintf("workflow({scriptPath: '%s'})", path)
				}
				r.do(reject, r.jsError("Error", what+": SyntaxError: "+syntaxMessage(cerr)))
				return
			}
			o := vm.NewObject()
			_ = o.Set("name", c.Name)
			_ = o.Set("fn", fn)
			r.do(resolve, o)
		})
	}()
	return vm.ToValue(p)
}
