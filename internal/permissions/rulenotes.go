package permissions

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"
)

// Notes on permission rules (Claude Code 2.1.354, D354-73; live:
// docs/cc-parity/captures/cc-2.1.354/rule-notes): when Write or Edit
// changes a settings file, the result tells the model which of the rules
// it added cannot work as written, or allow more than they say.

// ruleNotesHead opens the notes below a result.
const ruleNotesHead = "\n\nNotes on permission rules in this file:\n"

// settingsRules are the permission lists of a settings file.
type settingsRules struct {
	Permissions struct {
		Deny  []string `json:"deny"`
		Ask   []string `json:"ask"`
		Allow []string `json:"allow"`
	} `json:"permissions"`
}

// RuleNotes are the notes on the rules a change of the settings file at
// path adds, "" when there are none, the file is no settings file or its
// new text cannot be read.
func RuleNotes(path string, before, after []byte) string {
	if !strings.EqualFold(filepath.Base(filepath.Dir(path)), SettingsFolderName) {
		return ""
	}
	if n := filepath.Base(path); n != "settings.json" && n != "settings.local.json" {
		return ""
	}
	var was, now settingsRules
	if json.Unmarshal(after, &now) != nil {
		return ""
	}
	if json.Unmarshal(before, &was) != nil {
		was = settingsRules{}
	}
	var notes []string
	seen := map[string]bool{}
	for _, l := range []struct {
		effect   Effect
		was, now []string
	}{
		{Deny, was.Permissions.Deny, now.Permissions.Deny},
		{Ask, was.Permissions.Ask, now.Permissions.Ask},
		{Allow, was.Permissions.Allow, now.Permissions.Allow},
	} {
		for _, rule := range l.now {
			if oneOf(rule, l.was...) {
				continue
			}
			if note := RuleNote(rule, l.effect); note != "" && !seen[note] {
				seen[note] = true
				notes = append(notes, "- "+note)
			}
		}
	}
	if len(notes) == 0 {
		return ""
	}
	return ruleNotesHead + strings.Join(notes, "\n")
}

var (
	// driveParam is an MCP rule's content that begins with a drive.
	driveParam = regexp.MustCompile(`^([A-Za-z]):/`)
	drivePath  = regexp.MustCompile(`^[A-Za-z]:[/\\]`)
	// paramSpec is the "param:value" form of a rule's content.
	paramSpec = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*:`)
)

// RuleNote says what is wrong with a rule of the given effect that is
// accepted all the same ("" for nothing).
func RuleNote(rule string, effect Effect) string {
	open := strings.IndexByte(rule, '(')
	if open <= 0 || !strings.HasSuffix(rule, ")") {
		return ""
	}
	tool, spec := rule[:open], rule[open+1:len(rule)-1]
	if spec == "" || spec == "*" {
		return ""
	}
	if on := pathRuleOf[tool]; on != "" {
		if strings.HasSuffix(spec, ":*") || paramSpec.MatchString(spec) && !drivePath.MatchString(spec) {
			return ""
		}
		kind := "editing"
		if on == "Read" {
			kind = "reading"
		}
		return rule + " is not matched by file permission checks \u2014 only " + on + "(path) rules are. Use " + on + "(" + spec + ") instead (" + on + " rules cover all file-" + kind + " tools)."
	}
	if strings.HasPrefix(tool, "mcp__") {
		server, name, _ := strings.Cut(strings.TrimPrefix(tool, "mcp__"), "__")
		if m := driveParam.FindStringSubmatch(spec); m != nil && effect != Allow && server != "" && name != "" && name != "*" {
			return rule + " reads " + m[1] + " as a parameter name, not a drive. For a Windows path, put the parameter name first, as in (path:C:...). If " + m[1] + " is the parameter, add a space after the colon to clear this warning."
		}
		return ""
	}
	if tool != "Bash" {
		return ""
	}
	if prefix, ok := strings.CutSuffix(spec, ":*"); ok {
		if !hasWildcard(prefix) {
			return ""
		}
		note := rule + " mixes * with the trailing :* prefix syntax, so it is matched as a literal prefix (the * is not expanded) and "
		if strings.HasSuffix(strings.TrimRight(prefix, " "), "*") {
			note += "matches only commands containing a literal * at that position. "
		} else {
			note += "will likely never match. "
		}
		if effect == Allow {
			return note + "Replace that * with the exact value you mean."
		}
		return note + "Use Bash(" + strings.TrimSuffix(prefix, "*") + "*) for wildcard matching."
	}
	if effect != Allow {
		return ""
	}
	prog, early := earlyWildcard(spec)
	if !early {
		return ""
	}
	note := rule + " has a wildcard before the rest of the command, so it also matches any options inserted at that position and approves them without a prompt. "
	if prog == "git" {
		return note + "For git, options such as -c and --exec-path can run arbitrary commands. Replace that * with the exact value you mean, or only use * after the subcommand (for example Bash(git status *))."
	}
	return note + "Replace that * with the exact value you mean, or only use * after the subcommand."
}

// earlyWildcard reports a shell rule with a "*" where options of the
// program may stand, before the rest of the command: the first word after
// the program and its options holds one, and a word that is neither an
// option nor a "*" follows.
func earlyWildcard(spec string) (prog string, early bool) {
	words := strings.Fields(spec)
	if len(words) < 3 || strings.Contains(words[0], "*") {
		return "", false
	}
	i := 1
	for i < len(words) && strings.HasPrefix(words[i], "-") && !hasWildcard(words[i]) {
		i++
	}
	if i == len(words) || !hasWildcard(words[i]) {
		return "", false
	}
	for _, w := range words[i+1:] {
		if w != "*" && !strings.HasPrefix(w, "-") {
			return words[0], true
		}
	}
	return "", false
}

// hasWildcard reports a "*" that no backslash quotes.
func hasWildcard(s string) bool {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '*':
			return true
		}
	}
	return false
}
