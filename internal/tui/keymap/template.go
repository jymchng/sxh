package keymap

import (
	"bytes"
	"strings"
)

// StripComments turns JSONC into JSON: it removes // and /* */ comments
// and trailing commas outside strings, keeping line breaks so decoder
// offsets still point at the right line. keybindings.json may carry
// comments (the /keybindings template does).
func StripComments(data []byte) []byte {
	if !bytes.Contains(data, []byte("/")) && !bytes.Contains(data, []byte(",")) {
		return data
	}
	var b bytes.Buffer
	b.Grow(len(data))
	inStr, esc := false, false
	for i := 0; i < len(data); i++ {
		c := data[i]
		if inStr {
			b.WriteByte(c)
			switch {
			case esc:
				esc = false
			case c == '\\':
				esc = true
			case c == '"':
				inStr = false
			}
			continue
		}
		switch {
		case c == '"':
			inStr = true
			b.WriteByte(c)
		case c == '/' && i+1 < len(data) && data[i+1] == '/':
			for i < len(data) && data[i] != '\n' {
				i++
			}
			if i < len(data) {
				b.WriteByte('\n')
			}
		case c == '/' && i+1 < len(data) && data[i+1] == '*':
			i += 2
			for i < len(data) && !(data[i] == '*' && i+1 < len(data) && data[i+1] == '/') {
				if data[i] == '\n' {
					b.WriteByte('\n')
				}
				i++
			}
			i++ // the closing '/'
			b.WriteByte(' ')
		default:
			b.WriteByte(c)
		}
	}
	return stripTrailingCommas(b.Bytes())
}

// stripTrailingCommas drops a comma followed (after whitespace) by } or ].
func stripTrailingCommas(data []byte) []byte {
	out := data[:0:0]
	inStr, esc := false, false
	for i := 0; i < len(data); i++ {
		c := data[i]
		if inStr {
			switch {
			case esc:
				esc = false
			case c == '\\':
				esc = true
			case c == '"':
				inStr = false
			}
			out = append(out, c)
			continue
		}
		if c == '"' {
			inStr = true
		}
		if c == ',' {
			j := i + 1
			for j < len(data) && (data[j] == ' ' || data[j] == '\t' || data[j] == '\n' || data[j] == '\r') {
				j++
			}
			if j < len(data) && (data[j] == '}' || data[j] == ']') {
				continue
			}
		}
		out = append(out, c)
	}
	return out
}

// Template is the keybindings.json that /keybindings creates when the
// file does not exist, as Claude Code 2.1.337 writes it: plain JSON with
// "$schema", "$docs" and every default binding, by context (sxh's file
// is Claude Code's shape, so both links are Claude Code's). Applying it
// to the defaults changes nothing.
func Template() []byte {
	def := string(Default().JSON())
	return []byte(strings.Replace(def, "{\n  \"version\": 1,\n", "{\n"+
		"  \"$schema\": \"https://www.schemastore.org/claude-code-keybindings.json\",\n"+
		"  \"$docs\": \"https://code.claude.com/docs/en/keybindings\",\n", 1))
}
