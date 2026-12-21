package workflow

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"

	"github.com/dop251/goja"

	"github.com/sxh-io/sxh/internal/jsrt"
)

// JournalFile is the journal's name in a run's transcript directory.
const JournalFile = "journal.jsonl"

// JournalEntry is one line of journal.jsonl, in Claude Code 2.1.337's
// shape and key order.
type JournalEntry struct {
	Type                      string          `json:"type"`
	InputSha256               string          `json:"inputSha256,omitempty"`
	Key                       string          `json:"key,omitempty"`
	AgentID                   *string         `json:"agentId,omitempty"`
	Label                     string          `json:"label,omitempty"`
	Phase                     string          `json:"phase,omitempty"`
	Result                    json.RawMessage `json:"result,omitempty"`
	RemoteControlDeviceReport *bool           `json:"remoteControlDeviceReport,omitempty"`
	ToolsUsed                 []string        `json:"toolsUsed,omitempty"`
	SessionID                 string          `json:"sessionId,omitempty"`
}

func strp(s string) *string { return &s }

// Journal appends to and loads a run's journal.jsonl.
type Journal struct {
	Path string
	mu   sync.Mutex
}

// NewJournal is the journal of the transcript directory dir.
func NewJournal(dir string) *Journal { return &Journal{Path: filepath.Join(dir, JournalFile)} }

// Append writes one entry.
func (j *Journal) Append(e JournalEntry) error {
	if j == nil {
		return nil
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(j.Path), 0o700); err != nil {
		return err
	}
	b, err := marshalJS(e)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(j.Path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(b, '\n'))
	return err
}

// Exists reports whether the journal file is there.
func (j *Journal) Exists() bool {
	if j == nil {
		return false
	}
	_, err := os.Stat(j.Path)
	return err == nil
}

var reKey = regexp.MustCompile(`^v\d+:[0-9a-f]{64}$`)

// Load reads the journal (Claude Code's load and dKs).
func (j *Journal) Load() (*Replay, error) {
	if j == nil {
		return nil, nil
	}
	f, err := os.Open(j.Path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	var entries []JournalEntry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 64*1024*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var e JournalEntry
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		switch e.Type {
		case "launched":
		case "started", "result", "failed":
			if !reKey.MatchString(e.Key) || e.AgentID == nil {
				continue
			}
			if e.Type == "started" && *e.AgentID == "" {
				continue
			}
		default:
			continue
		}
		entries = append(entries, e)
	}
	return LoadReplay(entries), sc.Err()
}

// Replay is what a resumed run serves from: Claude Code's dKs.
type Replay struct {
	Results  map[string]JournalEntry
	Started  map[string][]JournalEntry
	Failed   map[string]bool
	Demoted  map[string]bool
	Replaced map[string]bool
	order    []string
}

// LoadReplay folds journal entries.
func LoadReplay(entries []JournalEntry) *Replay {
	r := &Replay{Results: map[string]JournalEntry{}, Started: map[string][]JournalEntry{},
		Failed: map[string]bool{}, Demoted: map[string]bool{}, Replaced: map[string]bool{}}
	for _, e := range entries {
		switch e.Type {
		case "result":
			if _, ok := r.Results[e.Key]; ok || r.Demoted[e.Key] || r.Failed[e.Key] {
				r.Replaced[e.Key] = true
			}
			if _, ok := r.Results[e.Key]; !ok {
				r.order = append(r.order, e.Key)
			}
			r.Results[e.Key] = e
			delete(r.Demoted, e.Key)
		case "started":
			if _, ok := r.Results[e.Key]; ok {
				delete(r.Results, e.Key)
				r.Demoted[e.Key] = true
			}
			r.Started[e.Key] = append(r.Started[e.Key], e)
		case "failed":
			delete(r.Results, e.Key)
			r.Failed[e.Key] = true
		}
	}
	return r
}

// InputSha256 is the inputSha256 of Claude Code 2.1.353's "launched"
// journal line: the hex sha256 of JSON.stringify([script, args]), args
// being the Workflow call's args (undefined, so null, when there are
// none). Found by a live probe (captures cc-2.1.353/workflow-input-sha):
// six runs that differ in the script or in args only; the bundle holds
// the field name only, its code is compiled.
func InputSha256(script string, args json.RawMessage) (string, error) {
	vm := goja.New()
	a := goja.Null()
	if len(args) > 0 {
		v, err := jsrt.Parse(vm, string(args))
		if err != nil {
			return "", err
		}
		a = v
	}
	s, err := jsrt.Stringify(vm, vm.NewArray(vm.ToValue(script), a))
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:]), nil
}

// CacheKey is Claude Code's Ws: "v2:" + sha256(prev \0 prompt \0 opts).
func CacheKey(prompt, canonOpts, prev string) string {
	h := sha256.New()
	h.Write([]byte(prev))
	h.Write([]byte{0})
	h.Write([]byte(prompt))
	h.Write([]byte{0})
	h.Write([]byte(canonOpts))
	return "v2:" + hex.EncodeToString(h.Sum(nil))
}

// forkHash is Claude Code's mr with "fork".
func forkHash(prev, kind string) string {
	return hashParts(prev, kind, []byte("fork"))
}

// slotHash is Claude Code's mr with a slot number.
func slotHash(prev, kind string, slot int) string {
	return hashParts(prev, kind, []byte(fmt.Sprintf("slot:%d", slot)))
}

// joinHash is Claude Code's mr with the slots' last keys.
func joinHash(prev, kind string, slots []string) string {
	var b bytes.Buffer
	b.WriteString("join")
	for _, s := range slots {
		b.WriteByte(0)
		b.WriteString(s)
	}
	return hashParts(prev, kind, b.Bytes())
}

func hashParts(prev, kind string, tail []byte) string {
	h := sha256.New()
	h.Write([]byte(prev))
	h.Write([]byte{0})
	h.Write([]byte(kind))
	h.Write([]byte{0})
	h.Write(tail)
	return hex.EncodeToString(h.Sum(nil))
}

// replacedHash is Claude Code's rn.
func replacedHash(key, agentID string) string {
	h := sha256.New()
	h.Write([]byte(key))
	h.Write([]byte("\x00replaced\x00"))
	h.Write([]byte(agentID))
	return hex.EncodeToString(h.Sum(nil))
}

// FirstMiss is the first agent() call a resumed run ran fresh.
type FirstMiss struct {
	Index  int
	Failed bool
}

// ResumeSummary is Claude Code's $s: the log line of a resumed run.
func ResumeSummary(hits, recorded int, miss *FirstMiss) string {
	if recorded == 0 {
		return ""
	}
	var s string
	if hits == 0 && miss != nil {
		s = fmt.Sprintf("Resume matched nothing: 0 of the journal's %d saved %s served from cache.", recorded, plural(recorded, "result"))
	} else {
		s = fmt.Sprintf("Resume: %d of the journal's %d saved %s served from cache.", hits, recorded, plural(recorded, "result"))
	}
	if miss == nil {
		return s
	}
	h := "has no saved result (it or a call before it changed through a script edit, a reorder or different args, an earlier resume re-ran it without finishing, or the earlier run never started it)"
	if miss.Failed {
		h = "left no saved result in the earlier run (it failed, was skipped or refused, or its result could not be saved)"
	}
	return fmt.Sprintf("%s Call %d and every call after it run fresh, not from cache: it %s.", s, miss.Index, h)
}

func plural(n int, w string) string {
	if n == 1 {
		return w
	}
	return w + "s"
}

// marshalJS marshals like JSON.stringify: no HTML escaping.
func marshalJS(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}
