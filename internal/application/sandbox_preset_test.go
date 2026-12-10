package application

import (
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/settings"
)

func presetSnap(files map[settings.Scope]string) *settings.Snapshot {
	var infos []settings.FileInfo
	for _, sc := range settings.Precedence {
		if body, ok := files[sc]; ok {
			infos = append(infos, settings.FileInfo{File: settings.Parse(sc, string(sc)+".json", []byte(body)), Loaded: true})
		}
	}
	return settings.Merge("/w", true, infos, nil, "/home")
}

// sandbox.credentials.preset (Claude Code 2.1.341): "standard" by
// default; "none" only from the trusted files; "standard" in the managed
// settings keeps filesystem.disabled to them; a project allowRead naming
// a store is ignored.
func TestSandboxCredentialsPreset(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if !(config.SandboxCredentials{}).HidesStores() {
		t.Fatal("the default hides the stores")
	}
	stores, readable := config.CredentialStores(home)
	if len(stores) != 8 || stores[0] != filepath.Join(home, ".ssh") || readable[0] != filepath.Join(home, ".ssh", "known_hosts") {
		t.Fatalf("stores %v readable %v", stores, readable)
	}
	apply := func(files map[settings.Scope]string) config.Sandbox {
		return applySandboxScopes(config.Sandbox{}, config.Sandbox{Filesystem: config.SandboxFilesystem{AllowRead: []string{filepath.Join(home, ".aws")}}}, presetSnap(files))
	}
	if got := apply(map[settings.Scope]string{settings.ScopeProject: `{"sandbox":{"credentials":{"preset":"none"}}}`}); !got.Credentials.HidesStores() {
		t.Fatal("a project turned the list off")
	}
	if got := apply(map[settings.Scope]string{settings.ScopeUser: `{"sandbox":{"credentials":{"preset":"none"}}}`}); got.Credentials.HidesStores() {
		t.Fatal("the user could not turn the list off")
	}
	// The project's allowRead naming a store is dropped.
	got := apply(map[settings.Scope]string{settings.ScopeProject: `{"sandbox":{"filesystem":{"allowRead":["` + filepath.Join(home, ".aws") + `"]}}}`})
	if len(got.Filesystem.AllowRead) != 0 {
		t.Fatalf("project allowRead kept: %v", got.Filesystem.AllowRead)
	}
	// Managed "standard": a user's filesystem.disabled does not count.
	got = applySandboxScopes(config.Sandbox{}, config.Sandbox{Filesystem: config.SandboxFilesystem{Disabled: true}}, presetSnap(map[settings.Scope]string{
		settings.ScopeManaged: `{"sandbox":{"credentials":{"preset":"standard"}}}`,
		settings.ScopeUser:    `{"sandbox":{"filesystem":{"disabled":true}}}`,
	}))
	if got.Filesystem.Disabled {
		t.Fatal("a user disabled the file system under a managed preset")
	}
}
