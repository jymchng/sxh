package cli

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/version"
)

// CONF-158: Claude Code's updater settings. requiredMinimumVersion and
// requiredMaximumVersion refuse the start with Claude Code's texts;
// minimumVersion and requiredMaximumVersion skip an update target;
// autoUpdatesChannel names the channel update follows (stable skips a
// release older than the running one); downloadsMirrorUrl moves the
// release site; install stable|latest saves the channel.
func TestUpdaterSettings(t *testing.T) {
	if msg := VersionPolicy("1.2.3", &UpdaterSettings{RequiredMinimumVersion: "1.3.0"}); !strings.HasPrefix(msg, "sxh 1.2.3 is older than the minimum version required by your organization (1.3.0).\nUpdate sxh using your organization's approved method") {
		t.Errorf("minimum: %q", msg)
	}
	if msg := VersionPolicy("1.2.3", &UpdaterSettings{RequiredMaximumVersion: "1.2.0"}); !strings.HasPrefix(msg, "sxh 1.2.3 is newer than the maximum version allowed by your organization (1.2.0).\nYour organization requires version 1.2.0 or older.") {
		t.Errorf("maximum: %q", msg)
	}
	for _, u := range []*UpdaterSettings{nil, {RequiredMinimumVersion: "1.2.3", RequiredMaximumVersion: "1.2.3"}, {RequiredMinimumVersion: "soon"}} {
		if msg := VersionPolicy("1.2.3", u); msg != "" {
			t.Errorf("%+v refused: %q", u, msg)
		}
	}
	if VersionPolicy("dev", &UpdaterSettings{RequiredMinimumVersion: "9.0.0"}) != "" {
		t.Error("a development build was refused")
	}

	saved := ""
	settings := &UpdaterSettings{}
	ReadUpdaterSettings = func(_ context.Context, save string) (*UpdaterSettings, error) {
		if save != "" {
			saved = save
		}
		c := *settings
		return &c, nil
	}
	t.Cleanup(func() { mirror = "" })
	const latest = "99.0.0"
	served := latest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mirror/latest" {
			http.Redirect(w, r, "/mirror/tag/v"+served, http.StatusFound)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	t.Setenv("SXH_DOWNLOAD_BASE", "http://127.0.0.1:1/unused")
	update := func() string {
		var out bytes.Buffer
		if err := updateRun(&out, nil); err != nil {
			return out.String() + "error: " + err.Error()
		}
		return out.String()
	}
	settings.DownloadsMirrorURL = "http://insecure.example"
	if got := update(); !strings.Contains(got, "downloadsMirrorUrl setting must be an https URL") {
		t.Errorf("http mirror: %s", got)
	}
	// httptest serves http, which a mirror may not be: the site comes
	// from SXH_DOWNLOAD_BASE here, the mirror is checked below.
	settings.DownloadsMirrorURL = ""
	t.Setenv("SXH_DOWNLOAD_BASE", srv.URL+"/mirror")
	settings.MinimumVersion = "100.0.0"
	if got := update(); !strings.Contains(got, "Skipping update to "+latest+": below your minimumVersion setting (100.0.0)") {
		t.Errorf("minimumVersion: %s", got)
	}
	settings.MinimumVersion, settings.RequiredMaximumVersion = "", "98.0.0"
	if got := update(); !strings.Contains(got, "Skipping update to "+latest+": above your organization's requiredMaximumVersion (98.0.0)") {
		t.Errorf("requiredMaximumVersion: %s", got)
	}
	settings.RequiredMaximumVersion, settings.AutoUpdatesChannel = "", "stable"
	if got := update(); !strings.Contains(got, "Checking for updates to stable version…") || !strings.Contains(got, "Installing update") {
		t.Errorf("stable channel: %s", got)
	}
	served = "0.0.1"
	if got := update(); !strings.Contains(got, "You're running "+version.String()+", which is newer than the stable channel's 0.0.1. Skipping update. To switch back to the channel version, run sxh install 0.0.1.") {
		t.Errorf("stable channel, newer build: %s", got)
	}
	if b, err := mirrorBase(&UpdaterSettings{DownloadsMirrorURL: "https://mirror.example/sxh/"}); err != nil || b != "https://mirror.example/sxh" {
		t.Errorf("mirror base: %q %v", b, err)
	}
	if mirror = "https://mirror.example/sxh"; releaseBase() != mirror {
		t.Errorf("releaseBase ignores the mirror: %s", releaseBase())
	}
	mirror = ""
	// install stable remembers the channel.
	settings.AutoUpdatesChannel = ""
	installDir = func() (string, error) { return t.TempDir(), nil }
	p, _ := run(t, installCommand(), "stable")
	var out bytes.Buffer
	_ = installRun(&out, p)
	if saved != "stable" {
		t.Errorf("install stable saved %q", saved)
	}
}
