package memory

import (
	"fmt"
	"strings"
	"unicode"
)

// Memory types a /remember note may carry (Claude Code's auto-memory
// types): who the user is, feedback on how to work, facts about the
// project, pointers to outside references.
var RememberTypes = []string{"user", "feedback", "project", "reference"}

// ValidRememberType reports whether t is a memory type ("" is untyped).
func ValidRememberType(t string) bool {
	if t == "" {
		return true
	}
	for _, x := range RememberTypes {
		if t == x {
			return true
		}
	}
	return false
}

// RememberTypedLine is RememberLine with a type: `- <date> (<type>): text`.
func RememberTypedLine(date, typ, text string) (string, error) {
	if !ValidRememberType(typ) {
		return "", fmt.Errorf("%w: type must be one of %s", ErrInvalidPath, strings.Join(RememberTypes, ", "))
	}
	line, err := RememberLine(date, text)
	if err != nil || typ == "" {
		return line, err
	}
	return strings.Replace(line, date+": ", date+" ("+typ+"): ", 1), nil
}

// MaxNearDuplicates bounds the near-duplicates a note reports.
const MaxNearDuplicates = 3

// NearDuplicates returns up to MaxNearDuplicates list items of an index
// whose words overlap the note's (Jaccard similarity of their lowercase
// words, dates and type tags left out, at least 0.5), most similar first.
func NearDuplicates(index, text string) []string {
	want := words(text)
	if len(want) == 0 {
		return nil
	}
	type hit struct {
		line  string
		score float64
	}
	var hits []hit
	for _, line := range strings.Split(index, "\n") {
		t := strings.TrimSpace(line)
		if !strings.HasPrefix(t, "- ") && !strings.HasPrefix(t, "* ") {
			continue
		}
		body := t[2:]
		// Drop a leading "<date>[ (<type>)]: " of a remembered note.
		if i := strings.Index(body, ": "); i > 0 && i <= 24 && len(body) > 10 && body[4] == '-' {
			body = body[i+2:]
		}
		have := words(body)
		if len(have) == 0 {
			continue
		}
		inter := 0
		for w := range want {
			if have[w] {
				inter++
			}
		}
		union := len(want) + len(have) - inter
		if score := float64(inter) / float64(union); score >= 0.5 {
			hits = append(hits, hit{t, score})
		}
	}
	for i := 1; i < len(hits); i++ {
		for j := i; j > 0 && hits[j].score > hits[j-1].score; j-- {
			hits[j], hits[j-1] = hits[j-1], hits[j]
		}
	}
	var out []string
	for i := 0; i < len(hits) && i < MaxNearDuplicates; i++ {
		out = append(out, hits[i].line)
	}
	return out
}

func words(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		out[w] = true
	}
	return out
}
