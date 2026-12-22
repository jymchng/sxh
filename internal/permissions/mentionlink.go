package permissions

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/sxh-io/sxh/internal/tools"
)

// An @-mention needs no prompt: the user named the file. A link in the
// project can name another file than the user means, so Claude Code
// 2.1.354 leaves out a mention that goes through a link of the project to
// what looks like a secret outside it, and one whose link is broken,
// unless a Read or Edit allow rule covers the target or it lies in an
// additional working directory (live:
// docs/cc-parity/captures/cc-2.1.354/paths).
const (
	MentionLinkSecret = "it goes through a symlink to what looks like a key or another secret outside the project. The link may be a trick: don't open it or its target, and tell the user."
	MentionLinkBroken = "it goes through a symlink that is broken or may lead outside the project. Find out where it leads before you open it."
)

// MentionLink says why the file or folder of a Read call that stands for
// an @-mention is not to be attached ("" to attach it).
func (s *Service) MentionLink(ctx context.Context, req tools.CheckRequest) (string, error) {
	q, _, rs, err := s.evaluateRules(ctx, req)
	if err != nil || q.Path == nil {
		return "", err
	}
	return mentionLink(q, rs), nil
}

func mentionLink(q Query, rs RuleSet) string {
	abs := filepath.ToSlash(q.Path.Abs)
	dirs := realDirs(workingDirs(q))
	if !inWorkingDirs(dirs, abs) {
		return "" // named outside as it is: the user means that file
	}
	real, unsettled := followPath(abs)
	if unsettled {
		return MentionLinkBroken
	}
	if inWorkingDirs(dirs, real) || pathRuleCovering(rs, q, "Read", real) != nil || pathRuleCovering(rs, q, "Edit", real) != nil {
		return ""
	}
	if _, err := os.Stat(real); err != nil {
		return MentionLinkBroken
	}
	if SecretPath(real) {
		return MentionLinkSecret
	}
	return ""
}

// backupSuffix is what editors and people add to the name of a copy.
var backupSuffix = regexp.MustCompile(`(?:~|\.(?:bak|old|orig|save|swp|backup))$`)

// exampleName: .env.example, app.env.sample.
var exampleName = regexp.MustCompile(`(?:^|[-_.])(?:example|sample|template|dist)(?:\.[^.]+)?$`)

// secretFolders hold keys and sign-ins: everything below them counts.
var secretFolders = regexp.MustCompile(`^\.(?:ssh|aws|azure|kube|docker|gnupg|secrets)$`)

// secretNames are the names of keys, tokens, sign-in files, shell start
// files and histories, in lower case and without a backup suffix. Probed
// name by name with Claude Code 2.1.354 (the list is in the capture's
// NOTES.md), with sxh's own files beside Claude Code's.
var secretNames = regexp.MustCompile(`^(?:` + strings.Join([]string{
	`.*\.(?:pem|key|p12|pfx|jks|keystore|kdbx|ovpn|tfvars|tfvars\.json|tfstate(?:\.\d+)?)`,
	`(?:.*_)?(?:rsa|dsa|ecdsa|ed25519)(?:_sk)?`, `id_mldsa87_p384`, `ssh_host_(?:rsa|dsa|ecdsa|ed25519)_key`, `\.?deploy_key`,
	`\.envrc`, `\.dev\.vars`,
	`.*secrets?\.(?:ya?ml|json|toml|env)`, `\.secrets`,
	`\.?credentials\.json`, `application_default_credentials\.json`,
	`service[-_]account(?:[-_]key)?\.json`, `serviceaccountkey\.json`,
	`[._]netrc`, `\.npmrc`, `\.pypirc`, `\.yarnrc(?:\.yml)?`, `\.git-credentials`, `\.gitconfig`, `\.pgpass`, `\.my\.cnf`, `\.mylogin\.cnf`,
	`\.s3cfg`, `\.boto`, `\.?htpasswd`, `\.htdigest`, `\.dockercfg`, `\.msmtprc`, `\.fetchmailrc`, `\.sentryclirc`, `\.clasprc\.json`,
	`\.transifexrc`, `\.databrickscfg`, `\.remote-sync\.json`, `\.wakatime\.cfg`, `\.terraformrc`, `terraform\.rc`, `\.?kubeconfig(?:\.ya?ml)?`,
	`\.vault-token`, `\.vault_pass(?:word)?(?:\.txt)?`, `\.api_key(?:\.txt)?`, `\.device-keys\.json`,
	`\.mcp\.json`, `\.(?:claude|sxh)(?:-[^.]+)?\.json`,
	`\.bash(?:rc|_profile|_login|_logout|_aliases)`, `\.profile`, `\.z(?:shrc|shenv|profile|login|logout)`, `config\.fish`, `microsoft\..*_profile\.ps1`,
	`\.(?:bash|zsh|python|node_repl|psql|mysql)_history`, `fish_history`, `consolehost_history\.txt`,
}, "|") + `)$`)

// secretPlaces are files whose folder makes them one.
var secretPlaces = regexp.MustCompile(`/(?:` + strings.Join([]string{
	`\.git/config`, `\.config/\.git`, `\.config/git/(?:config|credentials)`, `\.config/(?:gh|glab-cli|gcloud)`,
	`\.(?:claude|sxh)/(?:settings(?:\.local)?\.json|\.config\.json|credentials-meta\.json|http\.token)`,
	`\.gradle/gradle\.properties`, `\.m2/settings\.xml`, `\.cargo/credentials(?:\.toml)?`, `\.gem/credentials`,
	`\.terraform\.d/credentials\.tfrc\.json`, `\.docker/config\.json`,
}, "|") + `)(?:/|$)|^/proc/[^/]+/(?:task/[^/]+/)?environ$`)

// SecretPath reports a path whose name, or that of a folder on the way,
// is one keys, tokens and sign-ins usually have.
func SecretPath(p string) bool {
	p = strings.ToLower(filepath.ToSlash(p))
	parts := strings.Split(p, "/")
	for i, full := range parts {
		name := full
		for {
			cut := backupSuffix.ReplaceAllString(name, "")
			if cut == name || cut == "" {
				break
			}
			name = cut
		}
		parts[i] = name
		if strings.HasPrefix(name, ".") && !secretNames.MatchString(name) && secretNames.MatchString(name[1:]) && name != full {
			return true // .server.pem.swp, an editor's copy of server.pem
		}
		if secretFolders.MatchString(name) || secretNames.MatchString(name) || envName(full, name) {
			return true
		}
	}
	return secretPlaces.MatchString(strings.Join(parts, "/"))
}

// envName: .env and .env.<anything> but .env.example and its like, and
// <name>.env.
func envName(full, name string) bool {
	if name == ".env" {
		return true
	}
	if rest, ok := strings.CutPrefix(full, ".env."); ok {
		return !oneOf(rest, "example", "sample", "template", "dist")
	}
	return strings.HasSuffix(name, ".env") && !exampleName.MatchString(full)
}
