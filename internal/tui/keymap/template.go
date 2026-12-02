package keymap

import (
	"bytes"
	"fmt"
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

// Template is the commented keybindings.json that /keybindings creates
// when the file does not exist: an empty override list (so it changes
// nothing), the grammar, and the default table as comments.
func Template() []byte {
	var b strings.Builder
	b.WriteString(`// sxh-tui keybindings, in Claude Code's keybindings.json shape.
//
// Each block binds keys in one context; the innermost active context
// wins, then its parents, then "global":
//   "key": "<namespace>:<action>"   bind an action
//   "key": "command:<name>"         run a slash command
//   "key": null                     unbind a default key
// A chord is two keystrokes, the first non-printing: "ctrl+x ctrl+e".
// ctrl+c, ctrl+d, ctrl+m, ctrl+[, ctrl+i and ctrl+h are reserved.
// sxh-tui reloads this file when it changes; problems show in
// /keybindings and in the status area. Comments are allowed.
// ` + "`sxh-tui --print-keybindings`" + ` prints the effective table.
{
  "version": 1,
  "bindings": [
    // { "context": "global", "bindings": { "alt+h": "command:status" } },
    // { "context": "composer", "bindings": { "ctrl+g": null, "alt+e": "composer:externalEditor" } }
  ]
}

// Default bindings, by context (parent in brackets):
`)
	k := Default()
	for _, c := range k.Contexts() {
		list := k.Bindings(c)
		if len(list) == 0 {
			continue
		}
		b.WriteString("//\n// ")
		b.WriteString(string(c))
		if p := k.Parent(c); p != "" {
			fmt.Fprintf(&b, " [%s]", p)
		}
		b.WriteByte('\n')
		w := 0
		for _, bd := range list {
			w = max(w, len(bd.Keys))
		}
		aw := 0
		for _, bd := range list {
			aw = max(aw, len(bd.Action))
		}
		for _, bd := range list {
			desc := ""
			if info, ok := k.Action(bd.Action); ok {
				desc = info.Description
			}
			line := fmt.Sprintf("//   %-*s  %-*s  %s", w, bd.Keys, aw, bd.Action, desc)
			b.WriteString(strings.TrimRight(line, " "))
			b.WriteByte('\n')
		}
	}
	return []byte(b.String())
}
