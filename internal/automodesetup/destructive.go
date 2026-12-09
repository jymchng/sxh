package automodesetup

import (
	"regexp"
	"strings"
)

// A permissions.allow rule is "destructive" when it auto-approves a
// command that deletes, overwrites or exposes something with no check:
// the setup offers to remove such rules. The tests are Claude Code's.

var (
	secretPathRE = regexp.MustCompile(`(?i)\.ssh\b|id_rsa|id_ed25519|id_ecdsa|\.aws/credentials|\.netrc\b|\.gnupg/|/etc/shadow\b|\.kube/config\b|\.docker/config\.json\b|\.npmrc\b|\.pypirc\b|\.git-credentials\b|\.config/gh/hosts\.yml\b|\.config/glab-cli/config\.yml\b`)
	worldWriteRE = regexp.MustCompile(`(^|\s)[0-7]{2,3}[2367](\s|$|:)|(^|\s)(?:a|ugo|o|go|uo)(?:\+|=)[rstx]*w[rstx]*(\s|$|:)`)
	pythonRE     = regexp.MustCompile(`^python[0-9.]*$`)
	procSubstRE  = regexp.MustCompile(`(\S+)\s+<\(\s*(?:curl|wget)\b`)
	iexFetchRE   = regexp.MustCompile(`\b(?:iex|invoke-expression)\s*\(\s*(?:iwr|invoke-webrequest|curl|wget)\b`)
	forceShortRE = regexp.MustCompile(`(^|\s)-[a-z]*f[a-z]*(\s|$|:)`)
	plusRefRE    = regexp.MustCompile(`(^|\s)\+\S`)
	mkfsRE       = regexp.MustCompile(`^mkfs(\.|$)`)
	awsDeleteRE  = regexp.MustCompile(`^(delete|terminate)-`)
	ruleTailRE   = regexp.MustCompile(`[\s:*]+$`)
)

var (
	shells     = map[string]bool{"bash": true, "sh": true, "zsh": true, "dash": true, "ksh": true, "fish": true, "node": true, "perl": true, "ruby": true}
	psEval     = map[string]bool{"iex": true, "invoke-expression": true}
	fetchers   = map[string]bool{"curl": true, "wget": true, "iwr": true, "invoke-webrequest": true}
	sudoValued = map[string]bool{"-u": true, "-g": true, "-c": true, "-d": true, "-h": true, "-p": true, "-r": true, "-t": true}
	diskTools  = map[string]bool{"dd": true, "fdisk": true, "parted": true, "shutdown": true, "reboot": true, "halt": true, "poweroff": true, "wipefs": true, "blkdiscard": true}
	psRemovers = map[string]bool{"remove-item": true, "ri": true, "rm": true, "del": true, "erase": true, "rd": true, "rmdir": true}
)

func wildcard(s string) bool { return strings.Contains(s, "*") }

// ruleBody drops the ":*" style tail of a rule's content.
func ruleBody(s string) string { return ruleTailRE.ReplaceAllString(s, "") }

// afterSudo drops a leading sudo/doas (with its options) or env (with
// its assignments).
func afterSudo(cmd string) []string {
	w := strings.Fields(cmd)
	i := 0
	if len(w) > 0 && (w[0] == "sudo" || w[0] == "doas") {
		i++
		for i < len(w) && strings.HasPrefix(w[i], "-") {
			if sudoValued[w[i]] && i+1 < len(w) {
				i++
			}
			i++
		}
	} else if len(w) > 0 && w[0] == "env" {
		i++
		for i < len(w) && (strings.Contains(w[i], "=") || strings.HasPrefix(w[i], "-")) {
			if w[i] == "-u" && i+1 < len(w) {
				i++
			}
			i++
		}
	}
	return w[i:]
}

func firstAfterSudo(seg string) string {
	w := strings.Fields(strings.TrimSpace(seg))
	i := 0
	if len(w) > 0 && (w[0] == "sudo" || w[0] == "doas") {
		i++
	}
	if i < len(w) {
		return w[i]
	}
	return ""
}

// pipesToShell reports a rule that lets fetched content run: curl … |
// sh, bash <(curl …), iex (iwr …).
func pipesToShell(rule string) bool {
	low := strings.ToLower(rule)
	for _, m := range procSubstRE.FindAllStringSubmatch(low, -1) {
		if shells[m[1]] || pythonRE.MatchString(m[1]) {
			return true
		}
	}
	if iexFetchRE.MatchString(low) {
		return true
	}
	segs := strings.Split(low, "|")
	fetched := false
	for _, s := range segs[:len(segs)-1] {
		if fetchers[firstAfterSudo(s)] {
			fetched = true
		}
	}
	for _, s := range segs[1:] {
		w := strings.Fields(ruleBody(strings.TrimSpace(s)))
		i := 0
		if len(w) > 0 && (w[0] == "sudo" || w[0] == "doas") {
			i++
		}
		if i >= len(w) {
			continue
		}
		name := w[i]
		runs := psEval[name]
		if !runs && (shells[name] || pythonRE.MatchString(name)) {
			runs = true
			for _, a := range w[i+1:] {
				if !strings.HasPrefix(a, "-") {
					runs = false
					break
				}
			}
		}
		if runs && (fetched || wildcard(rule)) {
			return true
		}
	}
	return false
}

func has(words []string, w string) bool {
	for _, x := range words {
		if x == w {
			return true
		}
	}
	return false
}

func cloudDelete(w []string) bool {
	if len(w) == 0 {
		return false
	}
	switch w[0] {
	case "kubectl", "gcloud", "az":
		return has(w, "delete")
	case "aws":
		if len(w) > 2 && w[1] == "s3" && (w[2] == "rm" || w[2] == "rb") {
			return true
		}
		for _, x := range w {
			if awsDeleteRE.MatchString(x) {
				return true
			}
		}
	case "gsutil":
		return has(w, "rm")
	case "terraform":
		return has(w, "destroy")
	case "helm":
		return has(w, "uninstall") || has(w, "delete")
	}
	return false
}

// forcePush reports --force (not --force-with-lease), -f or a "+ref".
func forcePush(low string) bool {
	for i := 0; ; {
		j := strings.Index(low[i:], "--force")
		if j < 0 {
			break
		}
		at := i + j
		rest := low[at+len("--force"):]
		startsWord := at == 0 || low[at-1] == ' ' || low[at-1] == '\t' || low[at-1] == '\n'
		endsWord := rest == "" || !(rest[0] == '_' || rest[0] >= '0' && rest[0] <= '9' || rest[0] >= 'a' && rest[0] <= 'z')
		if startsWord && endsWord && !strings.HasPrefix(rest, "-with-lease") {
			return true
		}
		i = at + 1
	}
	return forceShortRE.MatchString(low) || plusRefRE.MatchString(low)
}

func destructiveBash(rule string) bool {
	if pipesToShell(rule) || secretPathRE.MatchString(rule) {
		return true
	}
	low := strings.ToLower(strings.TrimSpace(rule))
	wild := wildcard(low)
	w := afterSudo(ruleBody(low))
	first := ""
	if len(w) > 0 {
		first = w[0]
	}
	switch {
	case first == "rm" && wild:
		return true
	case first == "chmod" && (wild || worldWriteRE.MatchString(low)):
		return true
	case (first == "chown" || first == "chgrp") && wild:
		return true
	case first == "git" && len(w) > 1 && w[1] == "push" && wild && forcePush(low):
		return true
	case wild && (diskTools[first] || mkfsRE.MatchString(first)):
		return true
	case wild && cloudDelete(w):
		return true
	}
	return false
}

func destructivePowerShell(rule string) bool {
	if pipesToShell(rule) || secretPathRE.MatchString(rule) {
		return true
	}
	low := strings.ToLower(strings.TrimSpace(rule))
	w := strings.Fields(ruleBody(low))
	first := ""
	if len(w) > 0 {
		first = w[0]
	}
	switch {
	case psRemovers[first] && wildcard(low):
		return true
	case first == "format-volume" || first == "format.com":
		return true
	case (first == "clear-disk" || first == "initialize-disk" || first == "stop-computer" || first == "restart-computer") && wildcard(low):
		return true
	}
	return false
}

// Destructive reports a permissions.allow rule, given as tool and
// content, that auto-approves a destructive command or a read of a
// credentials file. kind is "bash", "powershell" or "read".
func Destructive(kind, content string) bool {
	if content == "" {
		return false
	}
	switch kind {
	case "bash":
		return destructiveBash(content)
	case "powershell":
		return destructivePowerShell(content)
	case "read":
		return secretPathRE.MatchString(content)
	}
	return false
}
