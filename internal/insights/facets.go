package insights

import (
	"context"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// Model makes one model call: prompt as the only user message, no system
// prompt, at most maxTokens of output. It returns the reply's text.
type Model func(ctx context.Context, prompt string, maxTokens int) (string, error)

// Facets are what the model extracts from a session, cached in
// usage-data/facets (Claude Code's schema).
type Facets struct {
	UnderlyingGoal         string         `json:"underlying_goal"`
	GoalCategories         map[string]int `json:"goal_categories"`
	Outcome                string         `json:"outcome"`
	UserSatisfactionCounts map[string]int `json:"user_satisfaction_counts"`
	ClaudeHelpfulness      string         `json:"claude_helpfulness"`
	SessionType            string         `json:"session_type"`
	FrictionCounts         map[string]int `json:"friction_counts"`
	FrictionDetail         string         `json:"friction_detail"`
	PrimarySuccess         string         `json:"primary_success"`
	BriefSummary           string         `json:"brief_summary"`
	// UserInstructions are the model's "user_instructions_to_claude",
	// when it gives them.
	UserInstructions []string `json:"user_instructions_to_claude,omitempty"`
	SessionID        string   `json:"session_id"`
}

// parseFacets decodes and validates a facets object (Claude Code's je).
func parseFacets(raw []byte) (*Facets, bool) {
	var probe map[string]json.RawMessage
	if json.Unmarshal(raw, &probe) != nil {
		return nil, false
	}
	isString := func(k string) bool {
		var s string
		return json.Unmarshal(probe[k], &s) == nil && probe[k] != nil
	}
	isObject := func(k string) bool {
		v := strings.TrimSpace(string(probe[k]))
		return strings.HasPrefix(v, "{")
	}
	if !isString("underlying_goal") || !isString("outcome") || !isString("brief_summary") ||
		!isObject("goal_categories") || !isObject("user_satisfaction_counts") || !isObject("friction_counts") {
		return nil, false
	}
	var f Facets
	// Counts may come back as non-integers: read them leniently.
	var loose struct {
		Facets
		GoalCategories         map[string]float64 `json:"goal_categories"`
		UserSatisfactionCounts map[string]float64 `json:"user_satisfaction_counts"`
		FrictionCounts         map[string]float64 `json:"friction_counts"`
		UserInstructions       []any              `json:"user_instructions_to_claude"`
	}
	_ = json.Unmarshal(raw, &loose)
	f = loose.Facets
	f.GoalCategories = ints(loose.GoalCategories)
	f.UserSatisfactionCounts = ints(loose.UserSatisfactionCounts)
	f.FrictionCounts = ints(loose.FrictionCounts)
	f.UserInstructions = nil
	for _, u := range loose.UserInstructions {
		if s, ok := u.(string); ok {
			f.UserInstructions = append(f.UserInstructions, s)
		}
	}
	return &f, true
}

func ints(m map[string]float64) map[string]int {
	out := make(map[string]int, len(m))
	for k, v := range m {
		out[k] = int(v)
	}
	return out
}

// clip cuts s to n characters (Claude Code's oe: no ellipsis).
func clip(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// hiddenTags are stripped from transcript texts (system reminders and
// the local command wrappers).
var hiddenTags = regexp.MustCompile(`(?s)<(system-reminder|local-command-caveat|local-command-stdout|local-command-stderr|command-name|command-message|command-args|task-notification)>.*?(?:</(?:system-reminder|local-command-caveat|local-command-stdout|local-command-stderr|command-name|command-message|command-args|task-notification)>|$)`)

func cleanText(t string) string { return strings.TrimSpace(hiddenTags.ReplaceAllString(t, "")) }

// transcriptLines are Claude Code's y$r lines of a session.
func transcriptLines(l *Log, userChars, assistantChars int) []string {
	var out []string
	for _, m := range l.Messages {
		switch m.Role {
		case "user":
			for _, t := range m.Texts {
				t = cleanText(t)
				if t == "" {
					continue
				}
				if m.CompactSummary {
					out = append(out, "[Summary of earlier conversation]: "+clip(t, userChars))
				} else {
					out = append(out, "[User]: "+clip(t, userChars))
				}
			}
		case "assistant":
			for _, t := range m.Texts {
				out = append(out, "[Assistant]: "+clip(t, assistantChars))
			}
			for _, u := range m.ToolUses {
				out = append(out, "[Tool: "+u.Name+"]")
			}
		}
	}
	return out
}

func header(meta Meta) []string {
	id := meta.SessionID
	if len(id) > 8 {
		id = id[:8]
	}
	return []string{
		"Session: " + id,
		"Date: " + meta.StartTime,
		"Project: " + meta.ProjectPath,
		"Duration: " + strconv.Itoa(meta.DurationMinutes) + " min",
	}
}

// transcriptText is Claude Code's St.
func transcriptText(l *Log) string {
	lines := append(header(ExtractMeta(l)), "")
	lines = append(lines, transcriptLines(l, 500, 300)...)
	return strings.Join(lines, "\n")
}

const (
	longTranscript = 30000
	chunkSize      = 25000
)

// summarizeChunk is Claude Code's At: a 3-5 sentence summary of a
// transcript chunk, or the chunk's first 2000 characters on failure.
func summarizeChunk(ctx context.Context, model Model, chunk string) string {
	text, err := model(ctx, chunkPrompt+chunk, 500)
	if err != nil || strings.TrimSpace(text) == "" {
		return clip(chunk, 2000)
	}
	return text
}

// sessionText is Claude Code's It: the transcript, or the summaries of
// its chunks when it is long.
func sessionText(ctx context.Context, model Model, l *Log) string {
	t := transcriptText(l)
	r := []rune(t)
	if len(r) <= longTranscript {
		return t
	}
	var chunks []string
	for i := 0; i < len(r); i += chunkSize {
		chunks = append(chunks, string(r[i:min(i+chunkSize, len(r))]))
	}
	sums := make([]string, len(chunks))
	var wg sync.WaitGroup
	for i, c := range chunks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sums[i] = summarizeChunk(ctx, model, c)
		}()
	}
	wg.Wait()
	lines := append(header(ExtractMeta(l)), "[Long session - "+strconv.Itoa(len(chunks))+" parts summarized]", "")
	return strings.Join(lines, "\n") + strings.Join(sums, "\n\n---\n\n")
}

var jsonObject = regexp.MustCompile(`(?s)\{.*\}`)

// ExtractFacets asks the model for a session's facets (Claude Code's Pt);
// nil when the answer is not a valid facets object.
func ExtractFacets(ctx context.Context, model Model, l *Log, sessionID string) *Facets {
	prompt := facetPrompt + sessionText(ctx, model, l) + facetSchema
	text, err := model(ctx, prompt, 4096)
	if err != nil {
		return nil
	}
	m := jsonObject.FindString(text)
	if m == "" {
		return nil
	}
	f, ok := parseFacets([]byte(m))
	if !ok {
		return nil
	}
	f.SessionID = sessionID
	return f
}
