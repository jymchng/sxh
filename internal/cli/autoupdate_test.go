package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/lockfile"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/version"
)

// releaseServer serves a release of version ver for this machine
// (archive and checksums) on a local server: no network.
func releaseServer(t *testing.T, ver string) *httptest.Server {
	t.Helper()
	name := fmt.Sprintf("sxh_%s_%s_%s", ver, runtime.GOOS, runtime.GOARCH)
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, bin := range []string{"sxh", "sxh-daemon"} {
		body := []byte("#!/bin/sh\necho " + bin + " " + ver + "\n")
		_ = tw.WriteHeader(&tar.Header{Name: name + "/" + bin, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg})
		_, _ = tw.Write(body)
	}
	_ = tw.Close()
	_ = zw.Close()
	archive := buf.Bytes()
	sum := sha256.Sum256(archive)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rel/latest":
			http.Redirect(w, r, "/rel/tag/v"+ver, http.StatusFound)
		case "/rel/download/v" + ver + "/" + name + ".tar.gz":
			_, _ = w.Write(archive)
		case "/rel/download/v" + ver + "/checksums.txt":
			fmt.Fprintf(w, "%s  %s.tar.gz\n", hex.EncodeToString(sum[:]), name)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// autoUpdateEnv isolates AutoUpdate: settings, global file, lock and
// install directory are the test's.
func autoUpdateEnv(t *testing.T, u *UpdaterSettings) (dir string) {
	t.Helper()
	dir = t.TempDir()
	oldRead, oldDir, oldLock, oldGlobal, oldVer, oldCommit := ReadUpdaterSettings, installDir, autoUpdateLock, autoUpdateGlobal, version.Version, version.Commit
	t.Cleanup(func() {
		ReadUpdaterSettings, installDir, autoUpdateLock, autoUpdateGlobal, version.Version, version.Commit = oldRead, oldDir, oldLock, oldGlobal, oldVer, oldCommit
		mirror = ""
		lastAutoUpdate = time.Time{}
	})
	ReadUpdaterSettings = func(context.Context, string) (*UpdaterSettings, error) { c := *u; return &c, nil }
	installDir = func() (string, error) { return filepath.Join(dir, "bin"), nil }
	autoUpdateLock = func() string { return filepath.Join(dir, "update.lock") }
	autoUpdateGlobal = func() *sxhhome.Global { return nil }
	version.Version, version.Commit = "1.0.0", "0123abc"
	lastAutoUpdate = time.Time{}
	for _, k := range []string{"DISABLE_AUTOUPDATER", "DISABLE_UPDATES", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"} {
		t.Setenv(k, "")
	}
	return dir
}

// OWN-101: the auto-updater installs a newer release in the background
// (both binaries), keeps the running version, honours the switches and
// the lock, and is throttled to one check per 5 minutes.
func TestAutoUpdate(t *testing.T) {
	ctx := context.Background()
	dir := autoUpdateEnv(t, &UpdaterSettings{})
	srv := releaseServer(t, "1.1.0")
	t.Setenv("SXH_DOWNLOAD_BASE", srv.URL+"/rel")

	r := AutoUpdate(ctx)
	if r.Status != AutoUpdateSuccess || r.Version != "1.1.0" {
		t.Fatalf("result %+v", r)
	}
	for _, bin := range []string{"sxh", "sxh-daemon"} {
		b, err := os.ReadFile(filepath.Join(dir, "bin", bin))
		if err != nil || !bytes.Contains(b, []byte(bin+" 1.1.0")) {
			t.Fatalf("%s not installed: %v %q", bin, err, b)
		}
	}
	if version.String() != "1.0.0" {
		t.Fatal("the running version changed")
	}
	if r := AutoUpdate(ctx); r.Status != AutoUpdateThrottled {
		t.Fatalf("second check within 5 minutes: %+v", r)
	}

	// Up to date.
	lastAutoUpdate = time.Time{}
	version.Version = "1.1.0"
	if r := AutoUpdate(ctx); r.Status != AutoUpdateUpToDate {
		t.Fatalf("up to date: %+v", r)
	}
	version.Version = "1.0.0"

	// minimumVersion skips it.
	lastAutoUpdate = time.Time{}
	ReadUpdaterSettings = func(context.Context, string) (*UpdaterSettings, error) {
		return &UpdaterSettings{MinimumVersion: "2.0.0"}, nil
	}
	if r := AutoUpdate(ctx); r.Status != AutoUpdateSkipped {
		t.Fatalf("minimumVersion: %+v", r)
	}
	ReadUpdaterSettings = func(context.Context, string) (*UpdaterSettings, error) { return &UpdaterSettings{}, nil }

	// Another sxh installs: lock contention, nothing done.
	lastAutoUpdate = time.Time{}
	l, err := lockfile.Acquire(filepath.Join(dir, "update.lock"))
	if err != nil {
		t.Fatal(err)
	}
	if r := AutoUpdate(ctx); r.Status != AutoUpdateLocked {
		t.Fatalf("locked: %+v", r)
	}
	_ = l.Release()

	// A failed download.
	lastAutoUpdate = time.Time{}
	t.Setenv("SXH_DOWNLOAD_BASE", srv.URL+"/nowhere")
	if r := AutoUpdate(ctx); r.Status != AutoUpdateFailed || r.Err == "" {
		t.Fatalf("failure: %+v", r)
	}
}

// OWN-121: when the environment, the global configuration or the build
// turns the updater off, the settings are not read: reading them runs a
// child process (`sxh-daemon updater-settings`) at every start.
func TestAutoUpdateOffReadsNoSettings(t *testing.T) {
	autoUpdateEnv(t, &UpdaterSettings{})
	reads := 0
	ReadUpdaterSettings = func(context.Context, string) (*UpdaterSettings, error) {
		reads++
		return &UpdaterSettings{}, nil
	}
	t.Setenv("DISABLE_AUTOUPDATER", "1")
	if r := AutoUpdate(context.Background()); r.Status != AutoUpdateDisabled || r.Disabled != "DISABLE_AUTOUPDATER" || reads != 0 {
		t.Fatalf("off by the environment: %+v after %d reads of the settings", r, reads)
	}
	// A development build (no release commit).
	t.Setenv("DISABLE_AUTOUPDATER", "")
	lastAutoUpdate = time.Time{}
	version.Commit = ""
	if r := AutoUpdate(context.Background()); r.Status != AutoUpdateDisabled || reads != 0 {
		t.Fatalf("a development build: %+v after %d reads of the settings", r, reads)
	}
}

func TestAutoUpdateOff(t *testing.T) {
	autoUpdateEnv(t, &UpdaterSettings{})
	env := map[string]string{}
	get := func(k string) string { return env[k] }
	if why := AutoUpdateOff(get, nil, nil); why != "" {
		t.Fatalf("off: %q", why)
	}
	env["DISABLE_AUTOUPDATER"] = "1"
	if why := AutoUpdateOff(get, nil, nil); why != "DISABLE_AUTOUPDATER" {
		t.Fatalf("%q", why)
	}
	env["DISABLE_UPDATES"] = "true"
	if why := AutoUpdateOff(get, nil, nil); why != "DISABLE_UPDATES" {
		t.Fatalf("%q", why)
	}
	env = map[string]string{}
	if why := AutoUpdateOff(get, &UpdaterSettings{Env: map[string]string{"DISABLE_AUTOUPDATER": "1"}}, nil); why != "DISABLE_AUTOUPDATER" {
		t.Fatalf("settings env: %q", why)
	}
	env["CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"] = "1"
	if why := AutoUpdateOff(get, nil, nil); why != "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC" {
		t.Fatalf("%q", why)
	}
	env = map[string]string{}
	g := &sxhhome.Global{}
	g.SetRaw(sxhhome.KeyAutoUpdates, json.RawMessage("false"))
	if why := AutoUpdateOff(get, nil, g); why != "config" {
		t.Fatalf("autoUpdates false: %q", why)
	}
	// A native install keeps updating (`sxh install` writes these).
	g.SetRaw(sxhhome.KeyInstallMethod, json.RawMessage(`"native"`))
	g.SetRaw(sxhhome.KeyAutoUpdatesProtectedForNative, json.RawMessage("true"))
	if why := AutoUpdateOff(get, nil, g); why != "" {
		t.Fatalf("native install: %q", why)
	}
	version.Commit = "none"
	if why := AutoUpdateOff(get, nil, nil); why != "development build" {
		t.Fatalf("source build: %q", why)
	}
	version.Version, version.Commit = "dev", "0123abc"
	if why := AutoUpdateOff(get, nil, nil); why != "development build" {
		t.Fatalf("dev build: %q", why)
	}
}

// Claude Code's `claude update` under DISABLE_UPDATES.
func TestUpdateRefusedUnderDisableUpdates(t *testing.T) {
	autoUpdateEnv(t, &UpdaterSettings{})
	t.Setenv("DISABLE_UPDATES", "1")
	t.Setenv("SXH_DOWNLOAD_BASE", "http://127.0.0.1:1/unused")
	var out bytes.Buffer
	if err := updateRun(&out, nil); err != nil || out.String() != "Updates are disabled by your administrator. Contact your IT team to get the latest version.\n" {
		t.Fatalf("%v %q", err, out.String())
	}
}
