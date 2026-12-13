package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/sxhhome"
)

// The deep link handler's registration and the list of local clones
// (knowledge 01:105), as Claude Code 2.1.337 does both in the
// background of an interactive start:
//
//   - the operating system is told that `sxh --handle-uri <uri>` opens
//     sxh-cli:// links. Linux: a desktop entry in the user's
//     applications folder and `xdg-mime default`; macOS: a small app
//     bundle in ~/Applications whose executable is a link to sxh,
//     registered with lsregister. Nothing is written when the entry
//     already names this binary, or when the setting
//     disableDeepLinkRegistration is "disable". A failure for lack of
//     permission or space is not tried again for a day.
//   - the folder of a session inside a GitHub clone is remembered under
//     the repository's name (the global githubRepoPaths, newest first),
//     which is where a link's `repo=owner/name` finds its folder.

// The handler's names (Claude Code: claude-code-url-handler.desktop,
// "Claude Code URL Handler", com.anthropic.claude-code-url-handler).
const (
	deepLinkDesktopFile = "sxh-url-handler.desktop"
	deepLinkHandlerName = "sxh URL Handler"
	deepLinkBundleID    = "io.sxh.url-handler"
	deepLinkFailedFile  = ".deep-link-register-failed"
	deepLinkRetryAfter  = 24 * time.Hour
	// globalRepoPaths is the global state key of the local clones:
	// {"owner/repo": ["/path", …]}, lower-case names, newest first.
	globalRepoPaths = "githubRepoPaths"
	lsregister      = "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"
)

// deepLinkRegistrar registers the handler; tests set its fields.
type deepLinkRegistrar struct {
	goos      string
	home      string
	dataHome  string // XDG_DATA_HOME, or ~/.local/share
	configDir string // sxh's folder: the failure marker lives here
	exe       string
	lookPath  func(string) (string, error)
	run       func(name string, args ...string) error
	now       func() time.Time
	logf      func(format string, args ...any)
}

func hostDeepLinkRegistrar(logf func(string, ...any)) deepLinkRegistrar {
	home, _ := os.UserHomeDir()
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" && home != "" {
		data = filepath.Join(home, ".local", "share")
	}
	exe, err := os.Executable()
	if err != nil {
		exe = ""
	}
	return deepLinkRegistrar{
		goos: runtime.GOOS, home: home, dataHome: data, configDir: sxhhome.Dir(), exe: exe, lookPath: exec.LookPath,
		run: func(name string, args ...string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			return exec.CommandContext(ctx, name, args...).Run()
		},
		now: time.Now, logf: logf,
	}
}

func (r deepLinkRegistrar) desktopPath() string {
	return filepath.Join(r.dataHome, "applications", deepLinkDesktopFile)
}

func (r deepLinkRegistrar) appPath() string {
	return filepath.Join(r.home, "Applications", deepLinkHandlerName+".app")
}

func (r deepLinkRegistrar) appBinary() string {
	return filepath.Join(r.appPath(), "Contents", "MacOS", "sxh")
}

// desktopExec is the desktop entry's Exec line.
func desktopExec(exe string) string { return `Exec="` + exe + `" --handle-uri %u` }

// registered reports whether the handler already names this binary.
func (r deepLinkRegistrar) registered() bool {
	switch r.goos {
	case "darwin":
		target, err := os.Readlink(r.appBinary())
		return err == nil && target == r.exe
	case "linux":
		b, err := os.ReadFile(r.desktopPath())
		return err == nil && strings.Contains(string(b), desktopExec(r.exe))
	}
	return false
}

// register writes the handler.
func (r deepLinkRegistrar) register() error {
	switch r.goos {
	case "darwin":
		app := r.appPath()
		if err := os.RemoveAll(app); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(r.appBinary()), 0o755); err != nil {
			return err
		}
		plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleIdentifier</key>
  <string>` + deepLinkBundleID + `</string>
  <key>CFBundleName</key>
  <string>` + deepLinkHandlerName + `</string>
  <key>CFBundleExecutable</key>
  <string>sxh</string>
  <key>CFBundleVersion</key>
  <string>1.0</string>
  <key>CFBundlePackageType</key>
  <string>APPL</string>
  <key>LSBackgroundOnly</key>
  <true/>
  <key>CFBundleURLTypes</key>
  <array>
    <dict>
      <key>CFBundleURLName</key>
      <string>sxh Deep Link</string>
      <key>CFBundleURLSchemes</key>
      <array>
        <string>` + deepLinkScheme + `</string>
      </array>
    </dict>
  </array>
</dict>
</plist>`
		if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(plist), 0o644); err != nil {
			return err
		}
		if err := os.Symlink(r.exe, r.appBinary()); err != nil {
			return err
		}
		_ = r.run(lsregister, "-R", app)
		r.logf("Registered %s:// protocol handler at %s", deepLinkScheme, app)
		return nil
	case "linux":
		path := r.desktopPath()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		entry := "[Desktop Entry]\nName=" + deepLinkHandlerName + "\nComment=Handle " + deepLinkScheme + ":// deep links for sxh\n" +
			desktopExec(r.exe) + "\nType=Application\nNoDisplay=true\nMimeType=x-scheme-handler/" + deepLinkScheme + ";\n"
		if err := os.WriteFile(path, []byte(entry), 0o644); err != nil {
			return err
		}
		if mime, err := r.lookPath("xdg-mime"); err == nil {
			if err := r.run(mime, "default", deepLinkDesktopFile, "x-scheme-handler/"+deepLinkScheme); err != nil {
				return fmt.Errorf("xdg-mime: %w", err)
			}
		}
		r.logf("Registered %s:// protocol handler at %s", deepLinkScheme, path)
		return nil
	}
	return fmt.Errorf("Unsupported platform: %s", r.goos)
}

// ensure registers the handler unless it is registered, turned off
// (disable is the setting's value) or failed within the last day.
func (r deepLinkRegistrar) ensure(disable string) {
	if disable == "disable" || (r.goos != "darwin" && r.goos != "linux") || r.exe == "" || r.home == "" {
		return
	}
	if r.registered() {
		return
	}
	marker := filepath.Join(r.configDir, deepLinkFailedFile)
	if st, err := os.Stat(marker); err == nil && r.now().Sub(st.ModTime()) < deepLinkRetryAfter {
		return
	}
	if err := r.register(); err != nil {
		r.logf("Failed to auto-register deep link protocol handler: %v", err)
		if errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.ENOSPC) {
			_ = os.WriteFile(marker, nil, 0o600)
		}
		return
	}
	r.logf("Auto-registered %s:// deep link protocol handler", deepLinkScheme)
	_ = os.Remove(marker)
}

var (
	gitHubHTTPS = regexp.MustCompile(`^(?:https?|ssh|git)://(?:[^@/]+@)?github\.com(?::\d+)?/([^/]+)/([^/]+?)(?:\.git)?/?$`)
	gitHubSCP   = regexp.MustCompile(`^(?:[^@/]+@)?github\.com:([^/]+)/([^/]+?)(?:\.git)?/?$`)
)

// gitHubSlug is "owner/repo" of a github.com remote address ("" for
// another host).
func gitHubSlug(remote string) string {
	remote = strings.TrimSpace(remote)
	for _, re := range []*regexp.Regexp{gitHubHTTPS, gitHubSCP} {
		if m := re.FindStringSubmatch(remote); m != nil {
			return m[1] + "/" + m[2]
		}
	}
	return ""
}

// originOf reads the origin remote's address from the configuration of
// the repository that holds dir, and the repository's root.
func originOf(dir string) (remote, root string) {
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			root = d
			break
		}
		if d == filepath.Dir(d) {
			return "", ""
		}
	}
	gitDir := findGitDir(root)
	if gitDir == "" {
		return "", ""
	}
	cfg := filepath.Join(gitDir, "config")
	if b, err := os.ReadFile(filepath.Join(gitDir, "commondir")); err == nil {
		common := strings.TrimSpace(string(b))
		if !filepath.IsAbs(common) {
			common = filepath.Join(gitDir, common)
		}
		cfg = filepath.Join(common, "config")
	}
	b, err := os.ReadFile(cfg)
	if err != nil {
		return "", ""
	}
	in := false
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			in = line == `[remote "origin"]`
			continue
		}
		if k, v, ok := strings.Cut(line, "="); in && ok && strings.TrimSpace(k) == "url" {
			return strings.TrimSpace(v), root
		}
	}
	return "", root
}

// trackRepoPath remembers the session's folder for its GitHub
// repository: the repository's root goes first in the repository's list
// of the global githubRepoPaths (Claude Code 2.1.337 `kMl`).
func trackRepoPath(l sxhhome.Layout, cwd string, logf func(string, ...any)) {
	if !l.Valid() {
		return
	}
	remote, root := originOf(cwd)
	slug := strings.ToLower(gitHubSlug(remote))
	if slug == "" {
		logf("Not in a GitHub repository, skipping path mapping update")
		return
	}
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	err := l.UpdateGlobal(func(g *sxhhome.Global) error {
		paths := map[string][]string{}
		_ = json.Unmarshal(g.Extra[globalRepoPaths], &paths)
		cur := paths[slug]
		if len(cur) > 0 && cur[0] == root {
			return nil
		}
		next := []string{root}
		for _, p := range cur {
			if p != root {
				next = append(next, p)
			}
		}
		paths[slug] = next
		raw, err := json.Marshal(paths)
		if err != nil {
			return err
		}
		if g.Extra == nil {
			g.Extra = map[string]json.RawMessage{}
		}
		g.Extra[globalRepoPaths] = raw
		return nil
	})
	if err != nil {
		logf("Error updating repo path mapping: %v", err)
	}
}

// deepLinkHousekeeping runs the two steps for an interactive start, in
// the background. Under "go test" only an explicit SXH_CONFIG_DIR is
// written, never the developer's own files, and nothing is registered.
func deepLinkHousekeeping(cwd, disable string, logf func(string, ...any)) {
	if testing.Testing() && !sxhhome.Overridden() {
		return
	}
	go func() {
		trackRepoPath(sxhhome.Default(), cwd, logf)
		if !testing.Testing() {
			hostDeepLinkRegistrar(logf).ensure(disable)
		}
	}()
}
