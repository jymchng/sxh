package agent

import (
	"bytes"
	"encoding/json"
)

// loneSurrogates replaces the \uXXXX escapes of surrogates that have no
// partner in a call's input with \ufffd. Claude Code keeps such a
// string as JavaScript has it and sends U+FFFD in its place when the
// request is encoded (2.1.358, live, parity scenario oddedit2 step 74:
// a Write of "\ud83d" is sent back as "\ufffd", and U+FFFD is what both
// programs write to the file).
func loneSurrogates(input json.RawMessage) json.RawMessage {
	if !bytes.Contains(input, []byte(`\u`)) {
		return input
	}
	var out []byte // nil until an escape is replaced
	surrogate := func(i int) (hi, lo bool) {
		if i+6 > len(input) || input[i] != '\\' || input[i+1] != 'u' || (input[i+2] != 'd' && input[i+2] != 'D') {
			return false, false
		}
		switch input[i+3] {
		case '8', '9', 'a', 'b', 'A', 'B':
			return true, false
		case 'c', 'd', 'e', 'f', 'C', 'D', 'E', 'F':
			return false, true
		}
		return false, false
	}
	replace := func(i int) {
		if out == nil {
			out = append(make([]byte, 0, len(input)), input[:i]...)
		}
		out = append(out, `\ufffd`...)
	}
	keep := func(i, n int) {
		if out != nil {
			out = append(out, input[i:i+n]...)
		}
	}
	for i := 0; i < len(input); {
		if input[i] != '\\' || i+1 >= len(input) {
			keep(i, 1)
			i++
			continue
		}
		hi, lo := surrogate(i)
		switch {
		case hi:
			if _, next := surrogate(i + 6); next {
				keep(i, 12)
				i += 12
			} else {
				replace(i)
				i += 6
			}
		case lo:
			replace(i)
			i += 6
		default:
			keep(i, 2) // an escape of another kind, "\\" included
			i += 2
		}
	}
	if out == nil {
		return input
	}
	return out
}
