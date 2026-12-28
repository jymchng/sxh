package cli

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/cli/cmdline"
	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/version"
)

// `sxh install [target]` and `sxh update|upgrade`: Claude Code's
// native-build installer and updater, on sxh's GitHub releases (the same
// archives, checksums and layout as install.sh). Both binaries, sxh and
// sxh-daemon, are replaced side by side in the directory of the running
// sxh. $SXH_DOWNLOAD_BASE moves the release site (install.sh's variable);
// the managed downloadsMirrorUrl setting moves it for an organization
// (updater.go, with the other updater settings).

const releaseRepo = "jymchng/sxh"

// releaseBase is the release site: .../releases, with /latest and
// /download/<tag>/<file> below it.
func releaseBase() string {
	if mirror != "" {
		return mirror
	}
	if b := strings.TrimRight(os.Getenv("SXH_DOWNLOAD_BASE"), "/"); b != "" {
		return b
	}
	return "https://github.com/" + releaseRepo + "/releases"
}

// mirror is the checked downloadsMirrorUrl of the running command.
var mirror string

// loadUpdater reads the updater settings (nil when they cannot be read)
// and applies downloadsMirrorUrl.
func loadUpdater(ctx context.Context, saveChannel string) (*UpdaterSettings, error) {
	u, err := ReadUpdaterSettings(ctx, saveChannel)
	if err != nil {
		u = nil
	}
	m, err := mirrorBase(u)
	if err != nil {
		return nil, err
	}
	mirror = m
	return u, nil
}

var httpClient = &http.Client{Timeout: 5 * time.Minute}

// latestTag reads the tag /latest redirects to.
func latestTag(ctx context.Context) (string, error) {
	c := *httpClient
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releaseBase()+"/latest", nil)
	if err != nil {
		return "", err
	}
	resp, err := c.Do(req)
	if err != nil {
		return "", err
	}
	_ = resp.Body.Close()
	loc := resp.Header.Get("Location")
	if loc == "" {
		return "", fmt.Errorf("%s/latest names no release (status %s)", releaseBase(), resp.Status)
	}
	tag := path.Base(loc)
	if !strings.HasPrefix(tag, "v") || len(tag) < 2 || tag[1] < '0' || tag[1] > '9' {
		return "", fmt.Errorf("cannot determine the latest release from %s/latest", releaseBase())
	}
	return tag, nil
}

// targetTag resolves install's [target]: stable, latest (both the
// latest release: sxh publishes one release line, so both channels
// point at it) or a version.
func targetTag(ctx context.Context, target string) (string, error) {
	switch target {
	case "", "stable", "latest":
		return latestTag(ctx)
	}
	v := strings.TrimPrefix(target, "v")
	if _, ok := parseVersion(v); !ok {
		// Claude Code's words for a target that is neither a channel nor
		// a version (2.1.358, live).
		return "", plainf("Invalid channel: %s. Use 'latest' or 'stable'", target)
	}
	return "v" + v, nil
}

// parseVersion reads major.minor.patch.
func parseVersion(v string) ([3]int, bool) {
	var out [3]int
	parts := strings.SplitN(strings.SplitN(v, "-", 2)[0], ".", 3)
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// newer reports whether version a is after b.
func newer(a, b string) bool {
	va, oka := parseVersion(a)
	vb, okb := parseVersion(b)
	if !oka || !okb {
		return a != b
	}
	for i := range va {
		if va[i] != vb[i] {
			return va[i] > vb[i]
		}
	}
	return false
}

func fetch(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download failed: %s: %s", url, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 512<<20))
}

// installDir is where the binaries go: the directory of the running sxh.
var installDir = func() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return filepath.Dir(exe), nil
}

// installRelease downloads the release tag for this machine, checks its
// checksum and puts sxh and sxh-daemon into dir.
func installRelease(ctx context.Context, tag, dir string) error {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		return plainf("sxh has builds for Linux and macOS only (this is %s)", runtime.GOOS)
	}
	ver := strings.TrimPrefix(tag, "v")
	name := fmt.Sprintf("sxh_%s_%s_%s", ver, runtime.GOOS, runtime.GOARCH)
	archive := name + ".tar.gz"
	url := releaseBase() + "/download/" + tag
	data, err := fetch(ctx, url+"/"+archive)
	if err != nil {
		return plainf("%v (is there a %s release with a %s/%s build?)", err, tag, runtime.GOOS, runtime.GOARCH)
	}
	want := ""
	if sums, err := fetch(ctx, url+"/checksums.txt"); err == nil {
		sc := bufio.NewScanner(strings.NewReader(string(sums)))
		for sc.Scan() {
			f := strings.Fields(sc.Text())
			if len(f) == 2 && strings.TrimPrefix(f[1], "*") == archive {
				want = f[0]
			}
		}
	}
	if want == "" {
		if one, err := fetch(ctx, url+"/"+archive+".sha256"); err == nil {
			if f := strings.Fields(string(one)); len(f) > 0 {
				want = f[0]
			}
		}
	}
	if want == "" {
		return plainf("no checksum published for %s at %s; refusing to install an unverified download", archive, url)
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); !strings.EqualFold(got, want) {
		return plainf("checksum mismatch for %s\n  expected %s\n  got      %s\nNothing was installed.", archive, want, got)
	}
	bins, err := untar(data, name, "sxh", "sxh-daemon")
	if err != nil {
		return plainf("cannot unpack %s: %v", archive, err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, bin := range []string{"sxh", "sxh-daemon"} {
		tmp := filepath.Join(dir, fmt.Sprintf(".%s.new.%d", bin, os.Getpid()))
		if err := os.WriteFile(tmp, bins[bin], 0o755); err != nil {
			return plainf("cannot write to %s: %v", dir, err)
		}
		if err := os.Rename(tmp, filepath.Join(dir, bin)); err != nil {
			_ = os.Remove(tmp)
			return plainf("cannot install %s: %v", filepath.Join(dir, bin), err)
		}
	}
	return nil
}

// untar returns the named files of the archive's top folder.
func untar(data []byte, top string, names ...string) (map[string][]byte, error) {
	zr, err := gzip.NewReader(strings.NewReader(string(data)))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(zr)
	want := map[string]bool{}
	for _, n := range names {
		want[top+"/"+n] = true
	}
	out := map[string][]byte{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if want[path.Clean(h.Name)] && h.Typeflag == tar.TypeReg {
			b, err := io.ReadAll(io.LimitReader(tr, 512<<20))
			if err != nil {
				return nil, err
			}
			out[path.Base(h.Name)] = b
		}
	}
	for _, n := range names {
		if out[n] == nil {
			return nil, fmt.Errorf("the archive does not contain %s", n)
		}
	}
	return out, nil
}

func installCommand() *cmdline.Command {
	return &cmdline.Command{
		Name: "install", Args: []cmdline.Arg{{Name: "[target]"}},
		Summary: "Install the sxh native build. Use [target] to pick a version (stable, latest, or a version number)",
		Options: []*cmdline.Option{opt("--force", "Install even if already installed")},
		Run:     local(installRun),
	}
}

// installRun is `sxh install` as Claude Code 2.1.358 prints it: all on
// stdout, a failure under "✘ Couldn't install sxh" with status 1.
func installRun(w io.Writer, p *cmdline.Parsed) error {
	fmt.Fprint(w, "\nChecking installation…\n")
	err := installDo(w, p)
	if err == nil {
		return nil
	}
	msg := err.Error()
	var pl plain
	if !errors.As(err, &pl) {
		msg = "sxh: " + msg
	}
	fmt.Fprintf(w, "✘ Couldn't install sxh\n\n%s\n\n\nTry running with --force to override checks\n", msg)
	return exitCode(1)
}

func installDo(w io.Writer, p *cmdline.Parsed) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	target := ""
	if len(p.Args) > 0 {
		target = p.Args[0]
	}
	if _, err := loadUpdater(ctx, ""); err != nil {
		return err
	}
	tag, err := targetTag(ctx, target)
	if err != nil {
		return err
	}
	// Claude Code's install remembers the channel it was given.
	if target == "stable" || target == "latest" {
		_, _ = ReadUpdaterSettings(ctx, target)
	}
	dir, err := installDir()
	if err != nil {
		return err
	}
	ver := strings.TrimPrefix(tag, "v")
	if ver == version.String() && !p.Has("force") {
		fmt.Fprintf(w, "sxh %s is already installed at %s (use --force to install it again)\n", ver, dir)
		return nil
	}
	fmt.Fprintf(w, "Installing sxh native build %s…\n", ver)
	if err := installRelease(ctx, tag, dir); err != nil {
		return err
	}
	// Claude Code's installer records the native build in the global
	// file (installMethod "native", legacy auto-updater off).
	_ = sxhhome.Default().RecordNativeInstall()
	fmt.Fprintf(w, "✔ sxh successfully installed!\n\n  Version: %s\n\n  Location: %s\n", ver, filepath.Join(dir, "sxh"))
	fmt.Fprintln(w)
	restartNotice(w)
	return nil
}

// restartNotice says how the running sxh gets the version just installed.
//
// Inside a session (a command the model ran, or one typed in a session's
// shell) it is Claude Code 2.1.346's notice of `claude update` in a
// running background session (S346-28): the session runs inside
// sxh-daemon, which keeps the older version until it is restarted, and
// `sxh respawn <id>` does that from another terminal. Elsewhere it says
// that the daemon restarts onto the new binary by itself.
func restartNotice(w io.Writer) {
	id := sessionGetenv("SXH_SESSION_ID")
	if id == "" {
		id = sessionGetenv("CLAUDE_CODE_SESSION_ID")
	}
	if id == "" {
		// sxh-daemon restarts onto its new binary by itself (OWN-101).
		fmt.Fprintln(w, "A running sxh-daemon restarts onto the new version once no turn is running (sxh daemon restart does it now)")
		return
	}
	fmt.Fprintf(w, "After updating, restart this background session from another terminal (may end running work): sxh respawn %s\n", runtimedir.SessionShort(id))
}

func updateCommand() *cmdline.Command {
	return &cmdline.Command{
		Name: "update", Aliases: []string{"upgrade"},
		Summary: "Check for updates and install if available; package-manager installs update through the package manager",
		Run:     local(updateRun),
	}
}

func updateRun(w io.Writer, _ *cmdline.Parsed) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	cur := version.String()
	u, err := loadUpdater(ctx, "")
	if err != nil {
		return err
	}
	// Claude Code 2.1.337's update command: DISABLE_UPDATES (the
	// environment or a settings file's env) refuses it, exit status 0.
	if envTrue(os.Getenv("DISABLE_UPDATES")) || (u != nil && envTrue(u.Env["DISABLE_UPDATES"])) {
		fmt.Fprintln(w, "Updates are disabled by your administrator. Contact your IT team to get the latest version.")
		return nil
	}
	channel := "latest"
	if u != nil && u.AutoUpdatesChannel == "stable" {
		channel = "stable"
	}
	fmt.Fprintf(w, "Current version: %s\n", cur)
	fmt.Fprintf(w, "Checking for updates to %s version…\n", channel)
	if _, ok := parseVersion(cur); !ok {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "Warning: Development builds can't be updated")
		return exitCode(1)
	}
	tag, err := latestTag(ctx)
	if err != nil {
		return plainf("Couldn't check for updates: %v", err)
	}
	latest := strings.TrimPrefix(tag, "v")
	if channel == "stable" && newer(cur, latest) {
		fmt.Fprintf(w, "You're running %s, which is newer than the stable channel's %s. Skipping update. To switch back to the channel version, run sxh install %s.\n", cur, latest, latest)
		return nil
	}
	if !newer(latest, cur) {
		fmt.Fprintln(w, "sxh is up to date!")
		return nil
	}
	if why := updateBlocked(latest, u); why != "" {
		fmt.Fprintf(w, "Skipping update to %s: %s\n", latest, why)
		return nil
	}
	fmt.Fprintf(w, "New version available: %s (current: %s)\nInstalling update…\n", latest, cur)
	dir, err := installDir()
	if err != nil {
		return err
	}
	if err := installRelease(ctx, tag, dir); err != nil {
		return err
	}
	fmt.Fprintf(w, "Successfully updated from %s to version %s\n", cur, latest)
	restartNotice(w)
	return nil
}
