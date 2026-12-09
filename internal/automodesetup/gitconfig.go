package automodesetup

import "strings"

// remoteURLs returns the url and pushurl values of the remote sections
// of a git config file, in file order. It reads the plain subset of the
// format: section headers, key = value lines, quoted values, comments.
func remoteURLs(config string) []string {
	const maxLines = 2000
	config = strings.TrimPrefix(config, "\xef\xbb\xbf")
	lines := strings.Split(strings.ReplaceAll(config, "\r\n", "\n"), "\n")
	if len(lines) > maxLines {
		lines = lines[:maxLines]
	}
	var out []string
	inRemote := false
	for i := 0; i < len(lines); i++ {
		line := strings.TrimLeft(lines[i], " \t")
		if strings.HasPrefix(line, "[") {
			end := strings.IndexByte(line, ']')
			if end < 0 {
				inRemote = false
				continue
			}
			inRemote = remoteSection(line[1:end])
			line = strings.TrimLeft(line[end+1:], " \t")
		}
		if line == "" || line[0] == '#' || line[0] == ';' || !inRemote {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:eq]))
		if key != "url" && key != "pushurl" {
			continue
		}
		raw := line[eq+1:]
		for strings.HasSuffix(raw, `\`) && i+1 < len(lines) {
			i++
			raw = raw[:len(raw)-1] + lines[i]
		}
		if v := configValue(raw); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// remoteSection reports `remote "name"` and the old `remote.name`.
func remoteSection(header string) bool {
	header = strings.TrimSpace(header)
	if i := strings.IndexAny(header, " \t"); i >= 0 {
		return strings.EqualFold(header[:i], "remote") && strings.HasPrefix(strings.TrimSpace(header[i:]), `"`)
	}
	if i := strings.IndexByte(header, '.'); i >= 0 {
		return strings.EqualFold(header[:i], "remote")
	}
	return false
}

// configValue reads a git config value: quotes removed, escapes
// resolved, a trailing comment dropped, outer spaces trimmed.
func configValue(raw string) string {
	var b strings.Builder
	quoted := false
	pending := ""
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		switch {
		case c == '\\' && i+1 < len(raw):
			i++
			b.WriteString(pending)
			pending = ""
			switch raw[i] {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			default:
				b.WriteByte(raw[i])
			}
		case c == '"':
			quoted = !quoted
		case !quoted && (c == '#' || c == ';'):
			return b.String()
		case !quoted && (c == ' ' || c == '\t' || c == '\r'):
			if b.Len() > 0 {
				pending += " "
			}
		default:
			b.WriteString(pending)
			pending = ""
			b.WriteByte(c)
		}
	}
	return b.String()
}
