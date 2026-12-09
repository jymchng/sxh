package web

// The raw result of WebFetch for Claude Code's built-in web-fetch agent
// (bundle 2.1.337 `WHs`): the page's own text in <fetched-web-content>
// tags under one "Fetched" line, instead of a small model's answer.
//
//	Fetched <url>[ from a non-preapproved source] (HTTP <code> <text>, <content type>, <n> characters[…]).
//	<fetched-web-content>
//	…page text…
//	</fetched-web-content>
//
// A page longer than the result may hold keeps its first part verbatim;
// the small model summarizes the rest for the caller's prompt (at most
// RawSummaryChars characters), and the "Fetched" line says so.

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// RawTag wraps the page text of a raw result.
const RawTag = "fetched-web-content"

// RawSummaryChars bounds the summary of the part of a page that does
// not fit a raw result (Claude Code's CIt).
const RawSummaryChars = 8000

// NonPreapprovedSource marks, in the "Fetched" line, a page whose host
// is not on the preapproved list.
const NonPreapprovedSource = "from a non-preapproved source"

var (
	contentTypeRe = regexp.MustCompile(`^[\w!#$&^.+-]{1,64}/[\w!#$&^.+-]{1,64}`)
	rawTagRe      = regexp.MustCompile(`(?i)<(\s*/?\s*` + RawTag + `)`)
)

// rawContentType is the media type shown in the "Fetched" line.
func rawContentType(ct string) string {
	if m := contentTypeRe.FindString(ct); m != "" {
		return m
	}
	return "unknown content type"
}

// rawEscape makes the wrapping tag inert inside the page text.
func rawEscape(text string) string { return rawTagRe.ReplaceAllString(text, `<\$1`) }

func readOn(offset int) string {
	return fmt.Sprintf(" — to read on, call %s again with the same url and offset: %d", ToolFetch, offset)
}

func (t *FetchTool) rawResult(ctx context.Context, in fetchInput, p *Page, offset int, preapproved bool) (string, error) {
	href := in.URL
	if u, err := url.Parse(in.URL); err == nil {
		href = u.String()
	}
	ct := rawContentType(p.ContentType)
	page := []rune(rawEscape(p.Content))
	total := len(page)
	rest := page[min(offset, total):]
	from := ""
	if offset > 0 {
		from = fmt.Sprintf(" from character %d", offset)
	}
	size := fmt.Sprintf("%d characters", total)
	switch {
	case from != "" && len(rest) == 0:
		size += fmt.Sprintf("; nothing is left to show from offset %d", offset)
	case from != "":
		size += ", shown" + from
	}
	shown := string(rest)
	if room := max(0, MaxMarkdownChars-(len([]rune(href))+len(ct))); len(rest) > room {
		summarize := room > RawSummaryChars
		keep := room
		if summarize {
			keep = room - RawSummaryChars
		}
		head, tail := rest[:keep], rest[keep:]
		size = fmt.Sprintf("%d characters, truncated to the first %d%s", total, len(head), from)
		shown = string(head)
		if summarize {
			read := tail
			if len(read) > MaxMarkdownChars {
				read = read[:MaxMarkdownChars]
			}
			unread := len(tail) - len(read)
			reached := total - len(tail)
			var summary string
			if t.Summarize != nil {
				s, err := t.Summarize(ctx, SecondaryPrompt(string(read), in.Prompt, preapproved, reached, total))
				if err != nil && ctx.Err() != nil {
					return "", ctx.Err()
				}
				if err == nil {
					summary = runePrefix(rawEscape(s), RawSummaryChars)
				}
			}
			more := ""
			if p.PersistedPath == "" && (summary == "" || unread > 0) {
				if summary == "" {
					more = readOn(reached)
				} else {
					more = readOn(reached + len(read))
				}
			}
			same := ""
			if more != "" {
				same = " at the same offset"
			}
			stop := fmt.Sprintf("[The verbatim page text stops here, %d of %d characters in; re-fetching this URL%s returns the same split.", reached, total, same)
			if summary == "" {
				size += fmt.Sprintf("; the remaining %d characters could not be summarized and were not read%s", len(tail), more)
				shown += "\n\n" + stop + fmt.Sprintf(" The remaining %d characters were NOT read: the secondary model call that would have summarized them did not complete.]", len(tail))
			} else {
				size += ", then a model-extracted summary of the rest"
				notRead := ""
				if unread > 0 {
					size += fmt.Sprintf("; the final %d characters were not read%s", unread, more)
					notRead = fmt.Sprintf(" (its final %d characters were not read at all)", unread)
				}
				shown += "\n\n" + stop + fmt.Sprintf(" What follows is a model-extracted summary, for your request, of the remaining %d characters%s.]\n", len(tail), notRead) + summary
			}
		}
	}
	source := ""
	if !preapproved {
		source = " " + NonPreapprovedSource
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Fetched %s%s (HTTP %d %s, %s, %s).\n<%s>\n%s\n</%s>", href, source, p.Code, p.CodeText, ct, size, RawTag, shown, RawTag)
	return b.String(), nil
}
