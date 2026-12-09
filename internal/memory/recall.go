package memory

import (
	"bufio"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Memory recall, as Claude Code 2.1.337 does it (wYt, KKi, JVi): a
// selector model picks, from the names and descriptions of the memory
// files, those that clearly help with the user's prompt; their first
// lines join the conversation in system reminders.

const (
	// RecallMaxCandidates bounds the files offered to the selector (the
	// most recently changed first).
	RecallMaxCandidates = 200
	// RecallMaxPicks bounds the memories recalled for one prompt.
	RecallMaxPicks = 5
	// RecallSessionBytes bounds the recalled text of one session.
	RecallSessionBytes = 61440
	// RecallSelectorMaxTokens is the selector answer's limit.
	RecallSelectorMaxTokens = 512
	// A recalled memory shows its first lines only.
	recallMaxLines = 200
	recallMaxBytes = 4096
	// frontmatter is read from the head of a file.
	recallHeadLines = 30
)

// RecallSelectorSystem is the selector's system prompt.
const RecallSelectorSystem = `You are selecting memories that will be useful to Claude Code as it processes a user's query. The first message lists the available memory files with their filenames and descriptions; subsequent messages each contain one user query.

Return a list of filenames for the memories that will clearly be useful to Claude Code as it processes the user's query (up to 5). Only include memories that you are certain will be helpful based on their name and description.
- If you are unsure if a memory will be useful in processing the user's query, then do not include it in your list. Be selective and discerning.
- If there are no memories in the list that would clearly be useful, feel free to return an empty list.
- Be especially conservative with user-profile and project-overview memories ([user], [project]). These describe the user's ongoing focus, not what every question is about. A profile saying "works on DB performance" is NOT relevant to a question that merely contains the word "performance" unless the question is actually about that DB work. Match on what the question IS ABOUT, not on surface keyword overlap with who the user is.
- Do not re-select memories you already returned for an earlier query in this conversation.

Reply with only a JSON object of the form {"selected_memories": ["<filename>", ...]}.
`

// RecallSelectorSchema is the selector answer's JSON schema.
const RecallSelectorSchema = `{"type":"object","properties":{"selected_memories":{"type":"array","items":{"type":"string"}}},"required":["selected_memories"],"additionalProperties":false}`

// RecallIntro precedes the first memory recalled for a prompt.
const RecallIntro = "Retrieved for possible relevance — use only if it actually applies to what the user asked.\n\n"

// RecallQuery is the selector's user message for a prompt.
func RecallQuery(prompt string) string { return "Select memories relevant to:\n" + prompt }

// Candidate is a memory file offered to the selector.
type Candidate struct {
	// Filename is relative to the memory directory, slash-separated.
	Filename    string
	Path        string
	Mtime       time.Time
	Type        string
	Description string
}

// RecallCandidates lists the memory files of dir (every .md file but the
// MEMORY.md index, hidden files and links left out), the most recently
// changed first, at most RecallMaxCandidates.
func RecallCandidates(dir string) []Candidate {
	var out []Candidate
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == dir {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || !d.Type().IsRegular() || !strings.HasSuffix(d.Name(), ".md") {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil || rel == IndexFile {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		out = append(out, Candidate{Filename: filepath.ToSlash(rel), Path: p, Mtime: fi.ModTime()})
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Mtime.After(out[j].Mtime) })
	if len(out) > RecallMaxCandidates {
		out = out[:RecallMaxCandidates]
	}
	for i := range out {
		out[i].Type, out[i].Description = headFields(out[i].Path)
	}
	return out
}

// headFields reads a memory's type and description from its frontmatter.
func headFields(path string) (typ, desc string) {
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	var head []string
	for n := 0; n < recallHeadLines && sc.Scan(); n++ {
		line := sc.Text()
		if n == 0 {
			if strings.TrimSpace(strings.TrimPrefix(line, "\ufeff")) != "---" {
				return "", ""
			}
			continue
		}
		if strings.TrimSpace(line) == "---" {
			break
		}
		head = append(head, line)
	}
	top, meta, _ := parseFrontmatter(strings.Join(head, "\n"))
	for _, f := range append(top, meta...) {
		switch f.key {
		case "description":
			desc = unquote(f.value)
		case "type":
			switch v := unquote(f.value); v {
			case "user", "feedback", "project", "reference":
				typ = v
			}
		}
	}
	return typ, desc
}

// RecallManifest is the selector's first message: one line per file.
func RecallManifest(cs []Candidate) string {
	lines := make([]string, 0, len(cs))
	for _, c := range cs {
		tag := ""
		if c.Type != "" {
			tag = "[" + c.Type + "] "
		}
		line := fmt.Sprintf("- %s%s (%s)", tag, c.Filename, c.Mtime.UTC().Format("2006-01-02T15:04:05.000Z"))
		if c.Description != "" {
			line += ": " + c.Description
		}
		lines = append(lines, line)
	}
	return "Available memories:\n" + strings.Join(lines, "\n")
}

// RecallText is the text of a recalled memory: its first 200 lines
// within 4096 bytes, with Claude Code's note when it was cut.
func RecallText(path string) (string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	text := strings.ReplaceAll(strings.TrimPrefix(string(data), "\ufeff"), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	byBytes, cut := false, false
	if len(lines) > recallMaxLines {
		lines, cut = lines[:recallMaxLines], true
	}
	var kept []string
	size := 0
	for _, l := range lines {
		size += len(l)
		if len(kept) > 0 {
			size++
		}
		if size > recallMaxBytes {
			byBytes, cut = true, true
			break
		}
		kept = append(kept, l)
	}
	out := strings.ToValidUTF8(strings.Join(kept, "\n"), "")
	if cut {
		limit := fmt.Sprintf("first %d lines", recallMaxLines)
		if byBytes {
			limit = fmt.Sprintf("%d byte limit", recallMaxBytes)
		}
		out += fmt.Sprintf("\n\n> This memory file was truncated (%s). Use the Read tool to view the complete file at: %s", limit, path)
	}
	return out, true
}
