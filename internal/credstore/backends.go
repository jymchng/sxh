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

// maxInteractiveLine bounds the command line `security -i` reads: its
// line reader is limited to about 4 KiB, and a longer line would be cut
// (and the item stored truncated). The key travels hex-encoded, two
// characters a byte.
const maxInteractiveLine = 4000

// ErrKeyTooLong is the Keychain's refusal of a key too long for
// `security -i`; Store.Set then keeps the key in the file.
var ErrKeyTooLong = errors.New("keychain: the key is too long for security's interactive input")

// Set implements Backend: `security -i` reads the command from its
// standard input, so the key (hex, -X) is on no command line. Its
// error output is never quoted: security may echo the command, key
// included.
func (k *Keychain) Set(ctx context.Context, provider, key string) error {
	line := fmt.Sprintf("add-generic-password -U -a %s -s %s -X %s\n", quote(Account()), quote(ServiceName(provider)), hex.EncodeToString([]byte(key)))
	if len(line) > maxInteractiveLine {
		return ErrKeyTooLong
	}
	_, errOut, code, err := k.run(ctx, securityBin, []string{"-i"}, line)
	switch {
	case err != nil:
		return fmt.Errorf("keychain: %v", err)
	case code != 0:
		return fmt.Errorf("keychain: security -i exited %d", code)
	case strings.TrimSpace(errOut) != "":
		// security -i reports a failed command on stderr and may still
		// exit 0.
		return errors.New("keychain: security -i reported an error")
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

// secretToolDirs are where secret-tool is looked for: system
// directories only, never $PATH, whose user-writable entries
// (~/.local/bin) could hold a planted program that the daemon would run
// every few seconds (security review 2026-12-11). As /usr/bin/security
// on macOS.
var secretToolDirs = []string{"/usr/bin", "/bin", "/usr/local/bin", "/run/current-system/sw/bin"}

// secretToolPath is the secret-tool of the first system directory that
// has one ("" when none does).
func secretToolPath() string {
	for _, d := range secretToolDirs {
		p := filepath.Join(d, "secret-tool")
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0 && st.Mode()&0o022 == 0 && ownedBy(st, secretToolOwner) {
			return p
		}
	}
	return ""
}

// secretToolOwner is the owner secret-tool must have: root, as the
// programs of a system directory (tests set their own uid).
var secretToolOwner = 0

// SecretTool keeps keys in the secret service through secret-tool.
type SecretTool struct {
	run Runner
	// bin is the program (secretToolPath; tests set it).
	bin string
}

// NewSecretTool returns the secret-tool backend over run.
func NewSecretTool(run Runner) *SecretTool { return &SecretTool{run: run, bin: secretToolPath()} }

// Name implements Backend.
func (s *SecretTool) Name() string { return NameSecretTool }

func (s *SecretTool) attrs(provider string) []string {
	return []string{"service", ServiceName(provider), "account", Account()}
}

// Available reports whether secret-tool is installed and a secret
// service answers: a lookup of an item nobody has exits 1 silently;
// without a service it complains on stderr.
func (s *SecretTool) Available(ctx context.Context) bool {
	if s.bin == "" {
		return false
	}
	_, errOut, code, err := s.run(ctx, s.bin, []string{"lookup", "service", "sxh-probe", "account", Account()}, "")
	return err == nil && (code == 0 || (code == 1 && strings.TrimSpace(errOut) == ""))
}

// tool runs secret-tool from its system directory.
func (s *SecretTool) tool(ctx context.Context, args []string, stdin string) (string, string, int, error) {
	if s.bin == "" {
		return "", "", -1, errors.New("secret-tool is not installed in a system directory (" + strings.Join(secretToolDirs, ", ") + ")")
	}
	return s.run(ctx, s.bin, args, stdin)
}

// Get implements Backend.
func (s *SecretTool) Get(ctx context.Context, provider string) (string, bool, error) {
	out, errOut, code, err := s.tool(ctx, append([]string{"lookup"}, s.attrs(provider)...), "")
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
	label := "sxh API key (" + provider + ")"
	if provider == pluginSecretsItem {
		label = "sxh plugin secrets"
	}
	args := append([]string{"store", "--label", label}, s.attrs(provider)...)
	_, errOut, code, err := s.tool(ctx, args, key)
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
	_, errOut, code, err := s.tool(ctx, append([]string{"clear"}, s.attrs(provider)...), "")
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
	if provider == pluginSecretsItem {
		raw := doc.Extra[filePluginSecrets]
		return string(raw), len(raw) > 0, nil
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
	if provider == pluginSecretsItem {
		if !json.Valid([]byte(key)) {
			return errors.New("credentials file: plugin secrets are not JSON")
		}
		if doc.Extra == nil {
			doc.Extra = map[string]json.RawMessage{}
		}
		doc.Extra[filePluginSecrets] = json.RawMessage(key)
		return f.write(doc)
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
	if provider == pluginSecretsItem {
		if _, ok := doc.Extra[filePluginSecrets]; !ok {
			return false, nil
		}
		delete(doc.Extra, filePluginSecrets)
		return true, f.write(doc)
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
