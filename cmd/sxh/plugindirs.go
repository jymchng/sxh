package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Session plugins: --plugin-dir (a directory or a .zip), --plugin-dir-no-mcp
// and --plugin-url (a .zip fetched over HTTP). Archives are unpacked
// into the user cache (<cache>/sxh/session-plugins/<sha256>) and the
// daemon loads the directories for the session only (session config
// plugin_dirs, plugin_dirs_no_mcp).

const (
	maxPluginArchive = 100 << 20 // bytes of one archive
	maxPluginFiles   = 10000
	maxPluginUnpack  = 500 << 20 // bytes unpacked
)

// pluginDirs resolves the paths of --plugin-dir: directories as absolute
// paths, archives unpacked.
func pluginDirs(paths []string) ([]string, error) {
	var out []string
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			return nil, err
		}
		st, err := os.Stat(abs)
		if err != nil {
			return nil, fmt.Errorf("Error: --plugin-dir %s: %v", p, err)
		}
		if st.IsDir() {
			out = append(out, abs)
			continue
		}
		if !strings.EqualFold(filepath.Ext(abs), ".zip") {
			return nil, fmt.Errorf("Error: --plugin-dir %s is neither a directory nor a .zip file", p)
		}
		data, err := os.ReadFile(abs)
		if err != nil {
			return nil, err
		}
		dir, err := unpackPlugin(data)
		if err != nil {
			return nil, fmt.Errorf("Error: --plugin-dir %s: %v", p, err)
		}
		out = append(out, dir)
	}
	return out, nil
}

// pluginURLs fetches and unpacks the archives of --plugin-url.
func pluginURLs(urls []string) ([]string, error) {
	var out []string
	cl := &http.Client{Timeout: 60 * time.Second}
	for _, u := range urls {
		u = strings.TrimSpace(u)
		if u == "" {
			continue
		}
		if !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
			return nil, fmt.Errorf("Error: --plugin-url %s: only http and https URLs are supported", u)
		}
		resp, err := cl.Get(u)
		if err != nil {
			return nil, fmt.Errorf("Error: --plugin-url %s: %v", u, err)
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxPluginArchive+1))
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("Error: --plugin-url %s: %v", u, err)
		}
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("Error: --plugin-url %s: HTTP %d", u, resp.StatusCode)
		}
		if len(data) > maxPluginArchive {
			return nil, fmt.Errorf("Error: --plugin-url %s: the archive exceeds %d MB", u, maxPluginArchive>>20)
		}
		dir, err := unpackPlugin(data)
		if err != nil {
			return nil, fmt.Errorf("Error: --plugin-url %s: %v", u, err)
		}
		out = append(out, dir)
	}
	return out, nil
}

// unpackPlugin unpacks a plugin archive into the cache, once per
// content. A single top-level folder holding everything is the plugin
// root.
func unpackPlugin(data []byte) (string, error) {
	sum := sha256.Sum256(data)
	base, err := os.UserCacheDir()
	if err != nil {
		base = os.TempDir()
	}
	dest := filepath.Join(base, "sxh", "session-plugins", hex.EncodeToString(sum[:12]))
	if st, err := os.Stat(dest); err == nil && st.IsDir() {
		return pluginRoot(dest), nil
	}
	zr, err := zip.NewReader(strings.NewReader(string(data)), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("not a zip archive: %v", err)
	}
	if len(zr.File) > maxPluginFiles {
		return "", fmt.Errorf("the archive has more than %d files", maxPluginFiles)
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dest), ".unpack-")
	if err != nil {
		if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
			return "", err
		}
		if tmp, err = os.MkdirTemp(filepath.Dir(dest), ".unpack-"); err != nil {
			return "", err
		}
	}
	defer os.RemoveAll(tmp)
	var total int64
	for _, f := range zr.File {
		name := filepath.FromSlash(f.Name)
		if filepath.IsAbs(name) || name == ".." || strings.HasPrefix(name, ".."+string(filepath.Separator)) || strings.Contains(name, string(filepath.Separator)+".."+string(filepath.Separator)) {
			return "", fmt.Errorf("unsafe path %q in the archive", f.Name)
		}
		target := filepath.Join(tmp, name)
		if !strings.HasPrefix(target, tmp+string(filepath.Separator)) {
			return "", fmt.Errorf("unsafe path %q in the archive", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return "", err
			}
			continue
		}
		if !f.Mode().IsRegular() {
			continue // no symlinks or devices
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return "", err
		}
		rc, err := f.Open()
		if err != nil {
			return "", err
		}
		mode := os.FileMode(0o644)
		if f.Mode()&0o111 != 0 {
			mode = 0o755
		}
		w, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			rc.Close()
			return "", err
		}
		n, err := io.Copy(w, io.LimitReader(rc, maxPluginUnpack-total+1))
		rc.Close()
		w.Close()
		if err != nil {
			return "", err
		}
		if total += n; total > maxPluginUnpack {
			return "", fmt.Errorf("the archive unpacks to more than %d MB", maxPluginUnpack>>20)
		}
	}
	if err := os.Rename(tmp, dest); err != nil {
		if st, e := os.Stat(dest); e != nil || !st.IsDir() {
			return "", err
		}
	}
	return pluginRoot(dest), nil
}

// pluginRoot is dir, or its only entry when that is a folder.
func pluginRoot(dir string) string {
	entries, err := os.ReadDir(dir)
	if err == nil && len(entries) == 1 && entries[0].IsDir() && !hasPluginManifest(dir) {
		return filepath.Join(dir, entries[0].Name())
	}
	return dir
}

func hasPluginManifest(dir string) bool {
	for _, p := range []string{filepath.Join(dir, "plugin.json"), filepath.Join(dir, ".claude-plugin", "plugin.json")} {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}
