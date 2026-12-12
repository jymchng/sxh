package settings

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func freeStore(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	user := filepath.Join(dir, "home", ".sxh", "settings.json")
	return NewStore(Paths{User: user}, nil, filepath.Join(dir, "home")), user
}

// CFG-19: an address below an object the schema does not detail
// ("providers.<name>.baseUrl", "daemon.http.enabled", "sandbox.enabled")
// writes that one member; the object is validated as the file would
// hold it, with the daemon's loader for providers and daemon.
func TestUpdateBelowPassthroughObjects(t *testing.T) {
	st, user := freeStore(t)
	set := func(key, value string) error {
		t.Helper()
		_, err := st.Update("", ScopeUser, key, OpSet, json.RawMessage(value))
		return err
	}
	if err := set("providers.main", `{"type":"openai","baseUrl":"http://localhost:4000/v1","model":"m","apiKeyEnv":"K"}`); err != nil {
		t.Fatal(err)
	}
	if err := set("providers.main.baseUrl", `"http://localhost:4001/v1"`); err != nil {
		t.Fatal(err)
	}
	if err := set("daemon.http.enabled", `false`); err != nil {
		t.Fatal(err)
	}
	if err := set("sandbox.enabled", `true`); err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Providers map[string]map[string]any `json:"providers"`
		Daemon    map[string]map[string]any `json:"daemon"`
		Sandbox   map[string]any            `json:"sandbox"`
	}
	data, _ := os.ReadFile(user)
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Providers["main"]["baseUrl"] != "http://localhost:4001/v1" || doc.Providers["main"]["type"] != "openai" ||
		doc.Daemon["http"]["enabled"] != false || doc.Sandbox["enabled"] != true {
		t.Fatalf("file: %s", data)
	}
	// The daemon's loader decides: a provider type it does not know.
	err := set("providers.main.type", `"nope"`)
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad provider type: %v", err)
	}
	if after, _ := os.ReadFile(user); string(after) != string(data) {
		t.Fatal("a refused update wrote the file")
	}
	// A member of something that is not an object.
	if err := set("providers.main.baseUrl.x", `1`); !errors.Is(err, ErrInvalid) {
		t.Fatalf("below a string: %v", err)
	}
	// Unknown top-level keys stay unknown, and so do members of closed
	// objects and of scalars.
	for _, key := range []string{"nope.x", "model.x", "providers..x", "permissions.nope"} {
		if err := set(key, `1`); !errors.Is(err, ErrUnknownKey) {
			t.Errorf("%s: %v, want ErrUnknownKey", key, err)
		}
	}
	// Unset removes the member, then the emptied objects.
	if _, err := st.Update("", ScopeUser, "sandbox.enabled", OpUnset, nil); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(user); strings.Contains(string(after), "sandbox") {
		t.Fatalf("sandbox left behind: %s", after)
	}
	// The registered key and the path of an address.
	k, path, err := KeyPath("providers.main.baseUrl")
	if err != nil || k.Name != KeyProviders || strings.Join(path, "/") != "providers/main/baseUrl" {
		t.Fatalf("KeyPath: %v %v %v", k, path, err)
	}
	if k, entry, err := SplitKey("providers.main.baseUrl"); err != nil || k.Name != KeyProviders || entry != "main.baseUrl" {
		t.Fatalf("SplitKey: %v %q %v", k, entry, err)
	}
	if _, path, _ := KeyPath("modelSettings.gpt-5.5.effortLevel"); strings.Join(path, "/") != "modelSettings/gpt-5.5/effortLevel" {
		t.Fatalf("KeyPath of a map entry: %v", path)
	}
}

// Lists below such an object take add and remove.
func TestUpdateFreeLists(t *testing.T) {
	st, user := freeStore(t)
	if _, err := st.Update("", ScopeUser, "sandbox.network.allowedDomains", OpAdd, json.RawMessage(`["a.example","b.example"]`)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Update("", ScopeUser, "sandbox.network.allowedDomains", OpAdd, json.RawMessage(`"a.example"`)); err != nil {
		t.Fatal(err)
	}
	res, err := st.Update("", ScopeUser, "sandbox.network.allowedDomains", OpRemove, json.RawMessage(`"b.example"`))
	if err != nil || !res.Changed {
		t.Fatal(res, err)
	}
	data, _ := os.ReadFile(user)
	var doc struct {
		Sandbox struct {
			Network struct {
				AllowedDomains []string `json:"allowedDomains"`
			} `json:"network"`
		} `json:"sandbox"`
	}
	if json.Unmarshal(data, &doc) != nil || len(doc.Sandbox.Network.AllowedDomains) != 1 || doc.Sandbox.Network.AllowedDomains[0] != "a.example" {
		t.Fatalf("file: %s", data)
	}
	if _, err := st.Update("", ScopeUser, "sandbox.enabled", OpSet, json.RawMessage(`true`)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Update("", ScopeUser, "sandbox.enabled", OpAdd, json.RawMessage(`"x"`)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("add on a boolean: %v", err)
	}
}

// The daemon-level keys are refused in a project file through an
// address below them too.
func TestUpdateFreeKeepsSourceRestrictions(t *testing.T) {
	st, _ := freeStore(t)
	ws := t.TempDir()
	_, err := st.Update(ws, ScopeProject, "daemon.http.enabled", OpSet, json.RawMessage(`false`))
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "daemon-level") {
		t.Fatalf("daemon in a project file: %v", err)
	}
	if _, err := os.Stat(ProjectPath(ws)); err == nil {
		t.Fatal("the project file was written")
	}
}

func TestReadAtDaemonStart(t *testing.T) {
	for key, want := range map[string]bool{
		"providers": true, "providers.main.baseUrl": true, "daemon.http.enabled": true, "apiKeyHelper": true,
		"customHeadersHelper": true, "proxyAuthHelper": true,
		"model": false, "sandbox.enabled": false, "permissions.allow": false, "env.X": false,
	} {
		if got := ReadAtDaemonStart(key); got != want {
			t.Errorf("ReadAtDaemonStart(%q) = %v", key, got)
		}
	}
	if !DaemonLevel("providers") || DaemonLevel("proxyAuthHelper") {
		t.Error("DaemonLevel")
	}
	if got := TypeTextAt("permissions.allow"); got != "list of permission rule" {
		t.Errorf("TypeTextAt(permissions.allow) = %q", got)
	}
	if got := TypeTextAt("providers.main.baseUrl"); got != "any" {
		t.Errorf("TypeTextAt(providers.main.baseUrl) = %q", got)
	}
	if TypeTextAt("nope") != "" {
		t.Error("TypeTextAt of an unknown key")
	}
}

func TestWriteFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a", "settings.json")
	if err := WriteFile(p, "", []byte("{}\n"), ScopeUser); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("user file: %v %v", fi, err)
	}
	if err := WriteFile(p, "", []byte("{}\n"), ScopeManaged); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("managed: %v", err)
	}
	// A project file whose directory leaves the workspace is refused.
	ws, out := filepath.Join(dir, "ws"), filepath.Join(dir, "out")
	_ = os.MkdirAll(ws, 0o755)
	_ = os.MkdirAll(out, 0o755)
	if err := os.Symlink(out, filepath.Join(ws, ".sxh")); err != nil {
		t.Skip(err)
	}
	if err := WriteFile(ProjectPath(ws), ws, []byte("{}\n"), ScopeProject); err == nil {
		t.Fatal("a write through a link out of the workspace")
	}
}
