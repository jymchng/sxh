package composer

import (
	"math/rand"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

// The pattern mentionToken stood for before PERF-TUI-04 (Claude Code's
// STo/SM), kept here as the reference.
var (
	refMentionBefore = regexp.MustCompile(`(?:^|\s)@("[^"]*"?|[\p{L}\p{N}\p{M}_\-./\\()\[\]~:]*)$`)
	refMentionChars  = regexp.MustCompile(`^[\p{L}\p{N}\p{M}_\-./\\()\[\]~:]+`)
	refMentionQuoted = regexp.MustCompile(`^[^"]*"?`)
)

func refMentionToken(buf []rune, cur int) (token, bool) {
	g := refMentionBefore.FindStringSubmatch(string(buf[:cur]))
	if g == nil {
		return token{}, false
	}
	body := g[1]
	start := cur - utf8.RuneCountInString(body) - 1
	after := string(buf[cur:])
	t := token{kind: menuMention, start: start}
	if strings.HasPrefix(body, `"`) {
		t.quoted = true
		if len(body) == 1 || !strings.HasSuffix(body, `"`) {
			body += refMentionQuoted.FindString(after)
		}
		q := strings.TrimPrefix(body, `"`)
		t.query = strings.TrimSuffix(q, `"`)
	} else {
		body += refMentionChars.FindString(after)
		t.query = body
	}
	t.end = start + 1 + utf8.RuneCountInString(body)
	return t, true
}

// TestMentionTokenMatchesPattern (PERF-TUI-04): the backward scan finds
// the same "@" token as Claude Code's pattern, for every caret of many
// random drafts made of the characters that matter.
func TestMentionTokenMatchesPattern(t *testing.T) {
	alphabet := []rune{'@', '@', '"', '"', ' ', '\t', '\n', ' ', '　', 'a', 'Z', '7', 'é', '́', '_', '-', '.', '/', '\\', '(', ')', '[', ']', '~', ':', ',', '!', '#', '😀', '�'}
	rng := rand.New(rand.NewSource(1))
	m := &Model{}
	check := func(buf []rune) {
		for cur := 0; cur <= len(buf); cur++ {
			m.buf, m.cur = buf, cur
			got, gok := m.mentionToken()
			want, wok := refMentionToken(buf, cur)
			if got != want || gok != wok {
				t.Fatalf("draft %q caret %d: got %+v %v, want %+v %v", string(buf), cur, got, gok, want, wok)
			}
		}
	}
	for _, s := range []string{"", "@", "@@", "a@b", "x @src/a.go y", `@"my file`, `@"my file" rest`, `say @"a b" @c`, `@"a @b`, `"@x`, `@""`, "\t@x\n@y"} {
		check([]rune(s))
	}
	for i := 0; i < 20000; i++ {
		buf := make([]rune, rng.Intn(14))
		for j := range buf {
			buf[j] = alphabet[rng.Intn(len(alphabet))]
		}
		check(buf)
	}
}
