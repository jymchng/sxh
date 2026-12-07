package main

import (
	"archive/zip"
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func pluginZip(t *testing.T, files map[string]string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// CONF-147: --plugin-dir takes a .zip and --plugin-url fetches one;
// both unpack into the user cache (a single top folder is the plugin
// root), and an archive that escapes its folder is refused.
func TestPluginArchives(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	data := pluginZip(t, map[string]string{"kit/plugin.json": `{"name":"kit"}`, "kit/commands/a.md": "A\n"})
	zipPath := filepath.Join(t.TempDir(), "kit.zip")
	if err := os.WriteFile(zipPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	dirs, err := pluginDirs([]string{zipPath})
	if err != nil || len(dirs) != 1 || filepath.Base(dirs[0]) != "kit" {
		t.Fatalf("dirs %v err %v", dirs, err)
	}
	if _, err := os.Stat(filepath.Join(dirs[0], "commands", "a.md")); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(data) }))
	defer srv.Close()
	urls, err := pluginURLs([]string{srv.URL + "/kit.zip"})
	if err != nil || len(urls) != 1 || urls[0] != dirs[0] {
		t.Fatalf("urls %v err %v", urls, err)
	}
	bad := pluginZip(t, map[string]string{"../evil/plugin.json": `{}`})
	if _, err := unpackPlugin(bad); err == nil || !strings.Contains(err.Error(), "unsafe path") {
		t.Fatalf("escape: %v", err)
	}
	if _, err := pluginDirs([]string{filepath.Join(t.TempDir(), "none")}); err == nil {
		t.Fatal("a missing path was accepted")
	}
}
