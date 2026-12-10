package credstore

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const fakeKey = "sk-test-credstore-0123456789"

// fakeRunner records the calls and plays security or secret-tool over a
// map of items.
type fakeRunner struct {
	items map[string]string // service -> key
	calls []fakeCall
	fail  bool // every command fails
}

type fakeCall struct {
	name  string
	args  []string
	stdin string
}

func (f *fakeRunner) run(_ context.Context, name string, args []string, stdin string) (string, string, int, error) {
	f.calls = append(f.calls, fakeCall{name, append([]string(nil), args...), stdin})
	if f.fail {
		return "", "the backend is locked", 51, nil
	}
	if f.items == nil {
		f.items = map[string]string{}
	}
	arg := func(flag string) string {
		for i, a := range args {
			if a == flag && i+1 < len(args) {
				return args[i+1]
			}
		}
		return ""
	}
	switch {
	case name == securityBin && len(args) > 0 && args[0] == "find-generic-password":
		k, ok := f.items[arg("-s")]
		if !ok {
			return "", "security: SecKeychainSearchCopyNext: The specified item could not be found in the keychain.", securityNotFound, nil
		}
		return k + "\n", "", 0, nil
	case name == securityBin && len(args) == 1 && args[0] == "-i":
		// add-generic-password -U -a "<user>" -s "<service>" -X <hex>
		words := strings.Fields(stdin)
		var svc, val string
		for i := range words {
			switch words[i] {
			case "-s":
				svc = strings.Trim(words[i+1], `"`)
			case "-X":
				b, _ := hex.DecodeString(words[i+1])
				val = string(b)
			}
		}
		if words[0] != "add-generic-password" || svc == "" {
			return "", "bad command", 1, nil
		}
		f.items[svc] = val
		return "", "", 0, nil
	case name == securityBin && len(args) > 0 && args[0] == "delete-generic-password":
		if _, ok := f.items[arg("-s")]; !ok {
			return "", "not found", securityNotFound, nil
		}
		delete(f.items, arg("-s"))
		return "", "", 0, nil
	case name == "secret-tool" && args[0] == "lookup":
		k, ok := f.items[args[2]]
		if !ok {
			return "", "", 1, nil
		}
		return k, "", 0, nil
	case name == "secret-tool" && args[0] == "store":
		f.items[args[4]] = stdin
		return "", "", 0, nil
	case name == "secret-tool" && args[0] == "clear":
		delete(f.items, args[2])
		return "", "", 0, nil
	}
	return "", "unexpected", 2, nil
}

func newFake() *fakeRunner { return &fakeRunner{items: map[string]string{}} }

func isolate(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SXH_CONFIG_DIR", "")
	t.Setenv("USER", "tester")
	return home
}

// AUTH-01: the Keychain backend speaks Claude Code's security commands,
// with sxh's item names, and the key is on no command line.
func TestKeychainBackend(t *testing.T) {
	isolate(t)
	ctx := context.Background()
	f := newFake()
	k := NewKeychain(f.run)
	if _, ok, err := k.Get(ctx, "claude"); ok || err != nil {
		t.Fatalf("Get on an empty keychain = %v %v", ok, err)
	}
	if err := k.Set(ctx, "claude", fakeKey); err != nil {
		t.Fatal(err)
	}
	got, ok, err := k.Get(ctx, "claude")
	if !ok || err != nil || got != fakeKey {
		t.Fatalf("Get = %q %v %v", got, ok, err)
	}
	for _, c := range f.calls {
		for _, a := range c.args {
			if strings.Contains(a, fakeKey) || strings.Contains(a, hex.EncodeToString([]byte(fakeKey))) {
				t.Fatalf("the key is on the command line: %v", c.args)
			}
		}
	}
	set := f.calls[1]
	if set.name != "/usr/bin/security" || set.args[0] != "-i" || !strings.HasPrefix(set.stdin, `add-generic-password -U -a "tester" -s "sxh-api-key-claude" -X `) {
		t.Fatalf("set call = %+v", set)
	}
	if removed, err := k.Delete(ctx, "claude"); !removed || err != nil {
		t.Fatalf("Delete = %v %v", removed, err)
	}
	if removed, err := k.Delete(ctx, "claude"); removed || err != nil {
		t.Fatalf("second Delete = %v %v", removed, err)
	}
}

// The item name carries a hash of SXH_CONFIG_DIR when it is set, as
// Claude Code's carries one of CLAUDE_CONFIG_DIR.
func TestServiceNameFollowsConfigDir(t *testing.T) {
	isolate(t)
	if got := ServiceName("p"); got != "sxh-api-key-p" {
		t.Fatalf("ServiceName = %q", got)
	}
	t.Setenv("SXH_CONFIG_DIR", t.TempDir())
	got := ServiceName("p")
	if !strings.HasPrefix(got, "sxh-api-key-p-") || len(got) != len("sxh-api-key-p-")+8 {
		t.Fatalf("ServiceName with SXH_CONFIG_DIR = %q", got)
	}
}

// AUTH-01: secret-tool reads the key from its standard input.
func TestSecretToolBackend(t *testing.T) {
	isolate(t)
	ctx := context.Background()
	f := newFake()
	s := NewSecretTool(f.run)
	if err := s.Set(ctx, "gw", fakeKey); err != nil {
		t.Fatal(err)
	}
	if c := f.calls[0]; c.stdin != fakeKey || strings.Contains(strings.Join(c.args, " "), fakeKey) {
		t.Fatalf("store call = %+v", c)
	}
	if got, ok, _ := s.Get(ctx, "gw"); !ok || got != fakeKey {
		t.Fatalf("Get = %q %v", got, ok)
	}
	if removed, err := s.Delete(ctx, "gw"); !removed || err != nil {
		t.Fatalf("Delete = %v %v", removed, err)
	}
	if _, ok, _ := s.Get(ctx, "gw"); ok {
		t.Fatal("the key survived Delete")
	}
}

// AUTH-01: the file fallback is mode 0600 in a 0700 directory, keeps
// other members, and is removed when empty.
func TestFileBackendPermissions(t *testing.T) {
	home := isolate(t)
	ctx := context.Background()
	dir := filepath.Join(home, ".sxh")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f := NewFile(FilePath())
	if f.Path() != filepath.Join(dir, "credentials.json") {
		t.Fatalf("path = %s", f.Path())
	}
	if err := f.Set(ctx, "a", fakeKey); err != nil {
		t.Fatal(err)
	}
	if m := f.Mode(); m != 0o600 {
		t.Fatalf("file mode = %o, want 600", m)
	}
	st, _ := os.Stat(dir)
	if st.Mode().Perm() != 0o700 {
		t.Fatalf("directory mode = %o, want 700", st.Mode().Perm())
	}
	if got, ok, err := f.Get(ctx, "a"); !ok || err != nil || got != fakeKey {
		t.Fatalf("Get = %q %v %v", got, ok, err)
	}
	// A member a later version wrote survives.
	b, _ := os.ReadFile(f.Path())
	b = []byte(strings.Replace(string(b), "{", `{"future": 1,`, 1))
	if err := os.WriteFile(f.Path(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.Set(ctx, "b", fakeKey+"b"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(f.Path()); !strings.Contains(string(b), `"future"`) {
		t.Fatalf("lost a member:\n%s", b)
	}
	for _, p := range []string{"a", "b"} {
		if _, err := f.Delete(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(f.Path()); err != nil {
		t.Fatalf("the file with a foreign member was removed: %v", err)
	}
}

// The store falls back to the file when the primary backend fails, and
// Get reads both.
func TestStoreFallsBackToFile(t *testing.T) {
	isolate(t)
	ctx := context.Background()
	f := newFake()
	f.fail = true
	st := &Store{Primary: NewKeychain(f.run), File: NewFile(FilePath())}
	backend, warning, err := st.Set(ctx, "p", "  "+fakeKey+"\n")
	if err != nil || backend != NameFile || warning == "" {
		t.Fatalf("Set = %q %q %v", backend, warning, err)
	}
	if strings.Contains(warning, fakeKey) {
		t.Fatal("the warning holds the key")
	}
	key, from, err := st.Get(ctx, "p")
	if key != fakeKey || from != NameFile {
		t.Fatalf("Get = %q %q %v", key, from, err)
	}
	if removed, _ := st.Delete(ctx, "p"); !removed {
		t.Fatal("Delete did not remove the file copy")
	}
}

func TestCleanKey(t *testing.T) {
	for _, bad := range []string{"", "  \n", "a\nb", "a\x00b", "a\x1bb"} {
		if _, err := CleanKey(bad); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("CleanKey(%q) accepted", bad)
		}
	}
	if k, err := CleanKey(" sk-test-x \r\n"); err != nil || k != "sk-test-x" {
		t.Errorf("CleanKey = %q %v", k, err)
	}
}

// The daemon's cache re-reads after TTL, and at once when asked.
func TestCachedKey(t *testing.T) {
	isolate(t)
	ctx := context.Background()
	f := NewFile(FilePath())
	c := NewCached(&Store{Primary: f})
	now := time.Unix(1000, 0)
	c.now = func() time.Time { return now }
	if k, _ := c.Key(ctx, "p", false); k != "" {
		t.Fatalf("key before set = %q", k)
	}
	_ = f.Set(ctx, "p", fakeKey)
	if k, _ := c.Key(ctx, "p", false); k != "" {
		t.Fatal("the cache was not used")
	}
	if k, b := c.Key(ctx, "p", true); k != fakeKey || b != NameFile {
		t.Fatalf("fresh read = %q %q", k, b)
	}
	_, _ = f.Delete(ctx, "p")
	now = now.Add(DefaultTTL + time.Second)
	if k, _ := c.Key(ctx, "p", false); k != "" {
		t.Fatal("a removed key outlived the TTL")
	}
}

func TestEnvHash(t *testing.T) {
	a := EnvHash("s1", "K", fakeKey)
	if a == "" || a == EnvHash("s2", "K", fakeKey) || a == EnvHash("s1", "K2", fakeKey) || a == EnvHash("s1", "K", fakeKey+"x") {
		t.Fatal("EnvHash does not separate salt, name and value")
	}
	if strings.Contains(a, fakeKey) || EnvHash("s", "K", "") != "" {
		t.Fatal("EnvHash leaks or hashes an empty value")
	}
	if len(ShortHash(fakeKey)) != 8 {
		t.Fatal("ShortHash is not 8 digits")
	}
}

// Open honours SXH_CREDENTIAL_STORE.
func TestOpenHonoursEnv(t *testing.T) {
	isolate(t)
	t.Setenv(EnvStore, "file")
	if n := Open().Name(); n != NameFile {
		t.Fatalf("Open with %s=file = %s", EnvStore, n)
	}
	t.Setenv(EnvStore, "keychain")
	if s := Open(); s.Name() != NameKeychain || s.File == nil {
		t.Fatalf("Open with keychain = %+v", s)
	}
}
