package credstore

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/sxhhome"
)

// goos is runtime.GOOS (tests).
var goos = runtime.GOOS

// Runner runs a program with stdin and returns its output and exit
// status (-1 when it could not run: err says why).
type Runner func(ctx context.Context, name string, args []string, stdin string) (stdout, stderr string, exit int, err error)

// runTimeout bounds one call of security or secret-tool.
const runTimeout = 10 * time.Second

// ExecRunner runs the program for real.
func ExecRunner(ctx context.Context, name string, args []string, stdin string) (string, string, int, error) {
	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return out.String(), errb.String(), ee.ExitCode(), nil
	}
	if err != nil {
		return "", "", -1, err
	}
	return out.String(), errb.String(), 0, nil
}

// firstLine is a command's error output for an error message: its
// first line, short. security and secret-tool never echo the secret.
func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// ---- macOS Keychain ----

// securityBin is Claude Code's path of the Keychain tool.
const securityBin = "/usr/bin/security"

// securityNotFound is security's exit status for a missing item
// (errSecItemNotFound).
const securityNotFound = 44

// Keychain keeps keys as generic passwords of the login Keychain.
type Keychain struct{ run Runner }

// NewKeychain returns the Keychain backend over run.
func NewKeychain(run Runner) *Keychain { return &Keychain{run: run} }

// Name implements Backend.
func (k *Keychain) Name() string { return NameKeychain }

// Get implements Backend.
func (k *Keychain) Get(ctx context.Context, provider string) (string, bool, error) {
	out, errOut, code, err := k.run(ctx, securityBin, []string{"find-generic-password", "-a", Account(), "-w", "-s", ServiceName(provider)}, "")
	switch {
	case err != nil:
		return "", false, fmt.Errorf("keychain: %v", err)
	case code == securityNotFound:
		return "", false, nil
	case code != 0:
		return "", false, fmt.Errorf("keychain: security exited %d: %s", code, firstLine(errOut))
	}
	key := strings.TrimRight(out, "\r\n")
	return key, key != "", nil
}

// Set implements Backend: `security -i` reads the command from its
// standard input, so the key (hex, -X) is on no command line.
func (k *Keychain) Set(ctx context.Context, provider, key string) error {
	line := fmt.Sprintf("add-generic-password -U -a %s -s %s -X %s\n", quote(Account()), quote(ServiceName(provider)), hex.EncodeToString([]byte(key)))
	_, errOut, code, err := k.run(ctx, securityBin, []string{"-i"}, line)
	switch {
	case err != nil:
		return fmt.Errorf("keychain: %v", err)
	case code != 0 || strings.TrimSpace(errOut) != "":
		// security -i reports a failed command on stderr and may still
		// exit 0.
		return fmt.Errorf("keychain: security exited %d: %s", code, firstLine(errOut))
	}
	return nil
}

// Delete implements Backend.
func (k *Keychain) Delete(ctx context.Context, provider string) (bool, error) {
	_, errOut, code, err := k.run(ctx, securityBin, []string{"delete-generic-password", "-a", Account(), "-s", ServiceName(provider)}, "")
	switch {
	case err != nil:
		return false, fmt.Errorf("keychain: %v", err)
	case code == securityNotFound:
		return false, nil
	case code != 0:
		return false, fmt.Errorf("keychain: security exited %d: %s", code, firstLine(errOut))
	}
	return true, nil
}

// quote quotes a word for security -i's command parser.
func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// ---- secret service (libsecret) ----

// SecretTool keeps keys in the secret service through secret-tool.
type SecretTool struct{ run Runner }

// NewSecretTool returns the secret-tool backend over run.
func NewSecretTool(run Runner) *SecretTool { return &SecretTool{run: run} }

// Name implements Backend.
func (s *SecretTool) Name() string { return NameSecretTool }

func (s *SecretTool) attrs(provider string) []string {
	return []string{"service", ServiceName(provider), "account", Account()}
}

// Available reports whether secret-tool is installed and a secret
// service answers: a lookup of an item nobody has exits 1 silently;
// without a service it complains on stderr.
func (s *SecretTool) Available(ctx context.Context) bool {
	if _, err := exec.LookPath("secret-tool"); err != nil {
		return false
	}
	_, errOut, code, err := s.run(ctx, "secret-tool", []string{"lookup", "service", "sxh-probe", "account", Account()}, "")
	return err == nil && (code == 0 || (code == 1 && strings.TrimSpace(errOut) == ""))
}

// Get implements Backend.
func (s *SecretTool) Get(ctx context.Context, provider string) (string, bool, error) {
	out, errOut, code, err := s.run(ctx, "secret-tool", append([]string{"lookup"}, s.attrs(provider)...), "")
	switch {
	case err != nil:
		return "", false, fmt.Errorf("secret-tool: %v", err)
	case code == 1 && strings.TrimSpace(errOut) == "":
		return "", false, nil
	case code != 0:
		return "", false, fmt.Errorf("secret-tool exited %d: %s", code, firstLine(errOut))
	}
	key := strings.TrimRight(out, "\r\n")
	return key, key != "", nil
}

// Set implements Backend: secret-tool store reads the secret from its
// standard input.
func (s *SecretTool) Set(ctx context.Context, provider, key string) error {
	args := append([]string{"store", "--label", "sxh API key (" + provider + ")"}, s.attrs(provider)...)
	_, errOut, code, err := s.run(ctx, "secret-tool", args, key)
	switch {
	case err != nil:
		return fmt.Errorf("secret-tool: %v", err)
	case code != 0:
		return fmt.Errorf("secret-tool exited %d: %s", code, firstLine(errOut))
	}
	return nil
}

// Delete implements Backend.
func (s *SecretTool) Delete(ctx context.Context, provider string) (bool, error) {
	_, had, gerr := s.Get(ctx, provider)
	_, errOut, code, err := s.run(ctx, "secret-tool", append([]string{"clear"}, s.attrs(provider)...), "")
	switch {
	case err != nil:
		return false, fmt.Errorf("secret-tool: %v", err)
	case code != 0 && strings.TrimSpace(errOut) != "":
		return false, fmt.Errorf("secret-tool exited %d: %s", code, firstLine(errOut))
	}
	return had && gerr == nil, nil
}

// ---- credentials.json ----

// FileName is the plaintext fallback, in sxh's directory.
const FileName = "credentials.json"

// FilePath is <sxh dir>/credentials.json ("" without a home).
func FilePath() string {
	d := sxhhome.Dir()
	if d == "" {
		return ""
	}
	return filepath.Join(d, FileName)
}

// File keeps keys in a JSON file of mode 0600 in a 0700 directory.
type File struct {
	path string
	mu   sync.Mutex
}

// NewFile returns the file backend at path.
func NewFile(path string) *File { return &File{path: path} }

// Name implements Backend.
func (f *File) Name() string { return NameFile }

// Path is the file.
func (f *File) Path() string { return f.path }

type fileDoc struct {
	APIKeys map[string]string `json:"apiKeys"`
	// Extra keeps members a later version wrote.
	Extra map[string]json.RawMessage `json:"-"`
}

func (f *File) read() (fileDoc, error) {
	var doc fileDoc
	if f.path == "" {
		return doc, errors.New("credentials file: no home directory")
	}
	b, err := os.ReadFile(f.path)
	if errors.Is(err, os.ErrNotExist) {
		return doc, nil
	}
	if err != nil {
		return doc, fmt.Errorf("credentials file: %v", err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return doc, fmt.Errorf("credentials file %s: not valid JSON", f.path)
	}
	if v, ok := raw["apiKeys"]; ok {
		if err := json.Unmarshal(v, &doc.APIKeys); err != nil {
			return doc, fmt.Errorf("credentials file %s: apiKeys is not an object of strings", f.path)
		}
		delete(raw, "apiKeys")
	}
	doc.Extra = raw
	return doc, nil
}

func (f *File) write(doc fileDoc) error {
	out := map[string]any{}
	for k, v := range doc.Extra {
		out[k] = v
	}
	if len(doc.APIKeys) > 0 {
		out["apiKeys"] = doc.APIKeys
	}
	if len(out) == 0 {
		err := os.Remove(f.path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return errors.New("credentials file: cannot encode")
	}
	dir := filepath.Dir(f.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("credentials file: %v", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("credentials file: %v", err)
	}
	if err := sxhhome.WriteFileAtomic(f.path, append(b, '\n'), 0o600); err != nil {
		return fmt.Errorf("credentials file: %v", err)
	}
	return nil
}

// Get implements Backend.
func (f *File) Get(_ context.Context, provider string) (string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	doc, err := f.read()
	if err != nil {
		return "", false, err
	}
	k, ok := doc.APIKeys[provider]
	return k, ok && k != "", nil
}

// Set implements Backend.
func (f *File) Set(_ context.Context, provider, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	doc, err := f.read()
	if err != nil {
		return err
	}
	if doc.APIKeys == nil {
		doc.APIKeys = map[string]string{}
	}
	doc.APIKeys[provider] = key
	return f.write(doc)
}

// Delete implements Backend.
func (f *File) Delete(_ context.Context, provider string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	doc, err := f.read()
	if err != nil {
		return false, err
	}
	if _, ok := doc.APIKeys[provider]; !ok {
		return false, nil
	}
	delete(doc.APIKeys, provider)
	return true, f.write(doc)
}

// Mode is the file's permission bits (0 when it does not exist).
func (f *File) Mode() os.FileMode {
	st, err := os.Stat(f.path)
	if err != nil {
		return 0
	}
	return st.Mode().Perm()
}
