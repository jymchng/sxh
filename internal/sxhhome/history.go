package sxhhome

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// HistoryRecord is one line of history.jsonl, in Claude Code's shape:
// the prompt as it was displayed (large pastes collapsed to
// "[Pasted text #N +L lines]"), the pasted texts it names, the time in
// milliseconds, the project and the session.
type HistoryRecord struct {
	Display        string                   `json:"display"`
	PastedContents map[string]PastedContent `json:"pastedContents"`
	Timestamp      int64                    `json:"timestamp"`
	Project        string                   `json:"project"`
	SessionID      string                   `json:"sessionId,omitempty"`
}

// PastedContent is a pasted text a history line names. A short text is
// inline (Content); a long one is the file paste-cache/<ContentHash>.txt.
type PastedContent struct {
	ID          int    `json:"id"`
	Type        string `json:"type"`
	Content     string `json:"content,omitempty"`
	ContentHash string `json:"contentHash,omitempty"`
}

// PasteInlineMax is the longest pasted text kept inside history.jsonl;
// longer ones go to paste-cache/ (Claude Code's limit).
const PasteInlineMax = 1024

// legacyHistory is the line shape of sxh versions that kept the history
// in $XDG_STATE_HOME/sxh/history.jsonl.
type legacyHistory struct {
	TS        time.Time `json:"ts"`
	Workspace string    `json:"workspace"`
	SessionID string    `json:"session_id"`
	Text      string    `json:"text"`
}

// HistoryPrompt is a decoded history line: the full text (pastes
// expanded) with its origin.
type HistoryPrompt struct {
	Time      time.Time
	Project   string
	SessionID string
	Text      string
}

var pastePlaceholder = regexp.MustCompile(`\[Pasted text #(\d+) \+\d+ lines?\]`)

// PasteHash names a pasted text in paste-cache/.
func PasteHash(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:8])
}

// EncodeHistory builds the history line of a prompt. display is the
// prompt with its collapsed pastes; pastes maps placeholder numbers to
// texts. Texts longer than PasteInlineMax are written to pasteDir (""
// keeps them inline) and named by hash.
func EncodeHistory(pasteDir string, p HistoryPrompt, display string, pastes map[int]string) ([]byte, error) {
	rec := HistoryRecord{
		Display: display, PastedContents: map[string]PastedContent{},
		Timestamp: p.Time.UnixMilli(), Project: p.Project, SessionID: p.SessionID,
	}
	if display == "" {
		rec.Display = p.Text
	}
	for _, m := range pastePlaceholder.FindAllStringSubmatch(rec.Display, -1) {
		n, err := strconv.Atoi(m[1])
		if err != nil {
			continue
		}
		text, ok := pastes[n]
		if !ok {
			continue
		}
		pc := PastedContent{ID: n, Type: "text"}
		if len(text) > PasteInlineMax && pasteDir != "" {
			hash := PasteHash(text)
			if err := writePaste(pasteDir, hash, text); err == nil {
				pc.ContentHash = hash
			} else {
				pc.Content = text
			}
		} else {
			pc.Content = text
		}
		rec.PastedContents[strconv.Itoa(n)] = pc
	}
	return json.Marshal(rec)
}

func writePaste(dir, hash, text string) error {
	path := filepath.Join(dir, hash+".txt")
	if _, err := os.Stat(path); err == nil {
		// Named again: the cleanup keeps what was used lately.
		now := time.Now()
		_ = os.Chtimes(path, now, now)
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return WriteFileAtomic(path, []byte(text), 0o600)
}

// DecodeHistory reads one history line, in the current shape or the one
// older sxh versions wrote. ok is false for a line that is neither or
// that holds no text. A pasted text whose cache file is gone leaves its
// placeholder in the text.
func DecodeHistory(pasteDir string, line []byte) (HistoryPrompt, bool) {
	var probe struct {
		Display *string `json:"display"`
		Text    *string `json:"text"`
	}
	if json.Unmarshal(line, &probe) != nil {
		return HistoryPrompt{}, false
	}
	if probe.Display == nil {
		var old legacyHistory
		if json.Unmarshal(line, &old) != nil || old.Text == "" {
			return HistoryPrompt{}, false
		}
		return HistoryPrompt{Time: old.TS, Project: old.Workspace, SessionID: old.SessionID, Text: old.Text}, true
	}
	var rec HistoryRecord
	if json.Unmarshal(line, &rec) != nil || rec.Display == "" {
		return HistoryPrompt{}, false
	}
	text := rec.Display
	if len(rec.PastedContents) > 0 {
		text = pastePlaceholder.ReplaceAllStringFunc(text, func(tok string) string {
			m := pastePlaceholder.FindStringSubmatch(tok)
			pc, ok := rec.PastedContents[m[1]]
			if !ok {
				return tok
			}
			if pc.ContentHash != "" && pasteDir != "" && !strings.ContainsAny(pc.ContentHash, `/\.`) {
				if b, err := os.ReadFile(filepath.Join(pasteDir, pc.ContentHash+".txt")); err == nil {
					return string(b)
				}
				return tok
			}
			if pc.Content != "" {
				return pc.Content
			}
			return tok
		})
	}
	return HistoryPrompt{Time: time.UnixMilli(rec.Timestamp).UTC(), Project: rec.Project, SessionID: rec.SessionID, Text: text}, true
}

// ConvertHistory rewrites the lines of a history file of an older sxh
// version in the current shape (lines already in it are kept). It
// returns the converted content.
func ConvertHistory(data []byte) []byte {
	var out []byte
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var probe struct {
			Display *string `json:"display"`
		}
		if json.Unmarshal([]byte(line), &probe) == nil && probe.Display != nil {
			out = append(append(out, line...), '\n')
			continue
		}
		p, ok := DecodeHistory("", []byte(line))
		if !ok {
			continue
		}
		b, err := EncodeHistory("", p, p.Text, nil)
		if err != nil {
			continue
		}
		out = append(append(out, b...), '\n')
	}
	return out
}

// WriteFileAtomic writes data to path through a temporary file in the
// same directory, so a reader never sees a partial file.
func WriteFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp.*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, werr := f.Write(data)
	if werr == nil {
		werr = f.Chmod(mode)
	}
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(tmp)
		return werr
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
