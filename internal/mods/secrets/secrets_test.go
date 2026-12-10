package secrets

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func rep(s string, n int) string { return strings.Repeat(s, n)[:n] }

func write(t *testing.T, dir, rel, body string) {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// MOD-132: the kinds and the report as Claude Code 2.1.341's scan gave
// them for the same files (live, 2026-12-10).
func TestScanAsClaudeCode(t *testing.T) {
	dir := t.TempDir()
	al := "aB3dE5gH7jK9mN1pQ2sT4vW6yZ8"
	files := map[string]string{
		"aws.txt":       "AKIA" + rep("ABCDEFGHIJKLMNOP", 16),
		"ant.txt":       "sk-ant-api03-" + rep(al, 93) + "AA",
		"antadmin.txt":  "sk-ant-admin01-" + rep(al, 93) + "AA",
		"slack.txt":     "xoxb-1234567890-1234567890123-" + rep(al, 24),
		"npm.txt":       "npm_" + rep(al, 36),
		"gitlab.txt":    "glpat-" + rep(al, 20),
		"stripe.txt":    "sk_live_" + rep(al, 24),
		"openai.txt":    "sk-proj-" + rep(al, 40) + "T3BlbkFJ" + rep(al, 40),
		"hf.txt":        "hf_" + rep("abcdefghijKLMNOPQRSTuvwxyzABCDEFGH", 34),
		"gho.txt":       "gho_" + rep(al, 36),
		"ghfine.txt":    "github_pat_" + rep(al, 82),
		"google.txt":    "AIza" + rep(al, 35),
		"pem.txt":       "-----BEGIN RSA PRIVATE KEY-----\nMIIEow" + rep(al, 60) + "\n-----END RSA PRIVATE KEY-----",
		"sendgrid.txt":  "SG." + rep(al, 22) + "." + rep(al, 43),
		"slackhook.txt": "https://hooks.slack.com/services/T12345678/B12345678/" + rep(al, 24),
		"jwt.txt":       "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0." + rep(al, 43),
		"url.txt":       "https://user:" + rep(al, 12) + "@example.com/x",
		"twilio.txt":    "SK" + rep("0123456789abcdef", 32),
		"dop.txt":       "dop_v1_" + rep("0123456789abcdef", 64),
	}
	for k, v := range files {
		write(t, dir, k, "value = \""+v+"\"\n")
	}
	r, err := Scan(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := `Result: possible secrets in 17 files. Values are not shown.
Scanned 19 files in ` + dir + ` for known key and token formats.
✘ ant.txt: Anthropic Key
✘ antadmin.txt: Anthropic Key
✘ aws.txt: AWS Access Token
✘ dop.txt: DigitalOcean PAT
✘ ghfine.txt: GitHub Fine Grained PAT
✘ gho.txt: GitHub OAuth
✘ gitlab.txt: GitLab PAT
✘ google.txt: GCP API Key
✘ hf.txt: HuggingFace Access Token
✘ npm.txt: NPM Access Token
✘ openai.txt: OpenAI API Key
✘ pem.txt: Private Key
✘ sendgrid.txt: SendGrid API Token
✘ slack.txt: Slack Bot Token
✘ slackhook.txt: Slack Webhook Url
✘ stripe.txt: Stripe Access Token
✘ twilio.txt: Twilio API Key
Result: possible secrets in 17 files. Values are not shown.`
	if got := r.Text(); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestScanEdgesAsClaudeCode(t *testing.T) {
	dir := t.TempDir()
	al := "aB3dE5gH7jK9mN1pQ2sT4vW6yZ8"
	write(t, dir, "two.txt", "a = \"AKIA"+rep("ABCDEFGHIJKLMNOP", 16)+"\"\nb = \"npm_"+rep(al, 36)+"\"\n")
	write(t, dir, "bin.dat", string([]byte{0, 1, 2, 255}))
	write(t, dir, "node_modules/x/t.txt", "npm_"+rep(al, 36))
	write(t, dir, "dir/ok.txt", "nothing")
	write(t, dir, "glpat-"+rep(al, 20)+".txt", "hi")
	write(t, dir, ".env", "X=\"xoxb-1234567890-1234567890123-"+rep(al, 24)+"\"")
	write(t, dir, ".git/config", "npm_"+rep(al, 36))
	if err := os.Symlink("/etc/passwd", filepath.Join(dir, "link.txt")); err != nil {
		t.Fatal(err)
	}
	r, err := Scan(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := `Result: possible secrets in 4 files; 1 file or folder was not scanned. Values are not shown.
Scanned 6 files in ` + dir + ` for known key and token formats.
✘ .env: Slack Bot Token
✘ <name holding a secret>: GitLab PAT
✘ node_modules/x/t.txt: NPM Access Token
✘ two.txt: AWS Access Token, NPM Access Token
⚠ link.txt: not scanned (a link, which the scan does not follow)
Result: possible secrets in 4 files; 1 file or folder was not scanned. Values are not shown.`
	if got := r.Text(); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if _, err := Scan(filepath.Join(dir, "missing")); err == nil || Refused(err.Error()) != "Result: the scan could not run: the scan could not read "+filepath.Join(dir, "missing")+"." {
		t.Fatalf("missing folder: %v", err)
	}
	empty := t.TempDir()
	write(t, empty, "a.txt", "hi")
	r, _ = Scan(empty)
	if got := r.Text(); got != "Result: no known key or token format found.\nScanned 1 file in "+empty+" for known key and token formats.\nResult: no known key or token format found." {
		t.Fatalf("clean: %s", got)
	}
}
