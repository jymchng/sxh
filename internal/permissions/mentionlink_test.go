package permissions

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSecretPath(t *testing.T) {
	for _, p := range []string{
		"/o/id_rsa", "/h/.ssh/config", "/h/.ssh/x.pub", "/o/.env", "/o/.env.local", "/o/.env.example.bak", "/o/prod.env", "/o/server.key", "/o/a.pem~",
		"/o/.server.pem.swp", "/h/.aws/x", "/h/.docker.bak/x", "/h/.config/gh/hosts.yml", "/h/.netrc", "/h/.bashrc", "/h/.zsh_history", "/o/credentials.json",
		"/o/db-secrets.yaml", "/o/service-account.json", "/h/.sxh/credentials.json", "/h/.sxh/settings.json", "/h/.claude/settings.json", "/o/terraform.tfstate.1.backup",
		"/o/ID_ED25519", "/proc/self/environ", "/o/a.pem/x", "/o/.git/config",
	} {
		if !SecretPath(p) {
			t.Errorf("want a secret: %s", p)
		}
	}
	for _, p := range []string{
		"/o/id_rsa.pub", "/o/.env.example", "/o/app.env.sample", "/o/env", "/o/a.crt", "/o/notes.txt", "/o/secret.txt", "/o/tokens.txt", "/o/aws-credentials.json",
		"/etc/passwd", "/etc/hostname", "/etc/ssh/ssh_config", "/o/secrets/x", "/h/.vscode/mcp.json", "/o/.git/HEAD", "/h/.claude/projects/a", "/o/keyboard.go", "/o/envelope",
	} {
		if SecretPath(p) {
			t.Errorf("want no secret: %s", p)
		}
	}
}

func TestMentionLink(t *testing.T) {
	w, out := linkTree(t)
	for _, p := range []string{"key/id_rsa", ".ssh/config"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(out, p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(out, p), []byte("K\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(w, "sub/.env"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{"k": out + "/key/id_rsa", "s": out + "/.ssh", "e": "sub/.env"} {
		if err := os.Symlink(target, filepath.Join(w, link)); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		path, rule, want string
	}{
		{w + "/k", "", MentionLinkSecret},
		{w + "/s", "", MentionLinkSecret},
		{w + "/s/config", "", MentionLinkSecret},
		{w + "/k", "Read", MentionLinkSecret},
		{w + "/k", "Read(k)", MentionLinkSecret},
		{w + "/k", "Read(/" + out + "/**)", ""},
		{w + "/k", "Edit(/" + out + "/**)", ""},
		{w + "/dang", "", MentionLinkBroken},
		{w + "/dlink/none", "", MentionLinkBroken},
		{w + "/loop", "", MentionLinkBroken},
		{w + "/link", "", ""},
		{w + "/dlink", "", ""},
		{w + "/e", "", ""},
		{w + "/sub/.env", "", ""},
		{w + "/none", "", ""},
		{out + "/key/id_rsa", "", ""},
	} {
		rs := defaultRules()
		if c.rule != "" {
			rs = linkRules(t, w, Allow, c.rule)
		}
		for _, mode := range []Mode{ModeDefault, ModeBypass} {
			if got := mentionLink(linkFileQuery(w, out, "Read", c.path, mode), rs); got != c.want {
				t.Errorf("%s %s %q: %q", mode, c.path, c.rule, got)
			}
		}
	}
	q := linkFileQuery(w, out, "Read", w+"/k", ModeDefault)
	q.WorkingDirs = []string{w, out}
	if got := mentionLink(q, defaultRules()); got != "" {
		t.Errorf("additional directory: %q", got)
	}
}
