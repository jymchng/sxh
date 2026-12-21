package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// UpdaterSettings are Claude Code's updater settings, as `sxh-daemon
// updater-settings` reads them (the settings package lives in the
// daemon, ARCH-01): autoUpdatesChannel and minimumVersion from any
// settings file, requiredMinimumVersion, requiredMaximumVersion and
// downloadsMirrorUrl from the managed (policy) settings only.
type UpdaterSettings struct {
	AutoUpdatesChannel     string `json:"autoUpdatesChannel,omitempty"`
	MinimumVersion         string `json:"minimumVersion,omitempty"`
	RequiredMinimumVersion string `json:"requiredMinimumVersion,omitempty"`
	RequiredMaximumVersion string `json:"requiredMaximumVersion,omitempty"`
	DownloadsMirrorURL     string `json:"downloadsMirrorUrl,omitempty"`
	// Env: DISABLE_AUTOUPDATER and DISABLE_UPDATES from the settings'
	// env.
	Env map[string]string `json:"env,omitempty"`
}

// ReadUpdaterSettings runs sxh-daemon updater-settings (replaced in
// tests; under go test the default reads nothing, so tests never read
// or write the machine's settings). saveChannel, when set, is written
// to the user settings first.
var ReadUpdaterSettings = func(ctx context.Context, saveChannel string) (*UpdaterSettings, error) {
	if testing.Testing() {
		return nil, errors.New("updater settings are not read under go test")
	}
	bin, err := daemonlink.FindDaemon()
	if err != nil {
		return nil, err
	}
	args := []string{"updater-settings"}
	if saveChannel != "" {
		args = append(args, "--save-channel", saveChannel)
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stderr = io.Discard
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s updater-settings: %v", bin, err)
	}
	var u UpdaterSettings
	if err := json.Unmarshal(out, &u); err != nil {
		return nil, fmt.Errorf("%s updater-settings: %v", bin, err)
	}
	return &u, nil
}

// atLeast reports whether version a >= b; ok is false when either is
// not a version.
func atLeast(a, b string) (ge, ok bool) {
	if _, oka := parseVersion(a); !oka {
		return false, false
	}
	if _, okb := parseVersion(strings.TrimPrefix(b, "v")); !okb {
		return false, false
	}
	return !newer(strings.TrimPrefix(b, "v"), a), true
}

// atMost reports whether version a <= b.
func atMost(a, b string) (le, ok bool) {
	if _, oka := parseVersion(a); !oka {
		return false, false
	}
	if _, okb := parseVersion(strings.TrimPrefix(b, "v")); !okb {
		return false, false
	}
	return !newer(a, strings.TrimPrefix(b, "v")), true
}

// VersionPolicy is Claude Code's startup check of the organization's
// requiredMinimumVersion and requiredMaximumVersion: the message sxh
// exits with, or "" (also for a development build and for values that
// are not versions, which Claude Code ignores).
func VersionPolicy(current string, u *UpdaterSettings) string {
	if u == nil {
		return ""
	}
	if r := u.RequiredMinimumVersion; r != "" {
		if ge, ok := atLeast(current, r); ok && !ge {
			return fmt.Sprintf("sxh %s is older than the minimum version required by your organization (%s).\n"+
				"Update sxh using your organization's approved method, then try again. If automatic updates are available, `sxh update` may also work.", current, r)
		}
	}
	if r := u.RequiredMaximumVersion; r != "" {
		if le, ok := atMost(current, r); ok && !le {
			return fmt.Sprintf("sxh %s is newer than the maximum version allowed by your organization (%s).\n"+
				"Your organization requires version %s or older. Install an approved version using your organization's approved method. `sxh install <version>` may also work.", current, r, r)
		}
	}
	return ""
}

// StartupVersionPolicy reads the updater settings and returns the
// startup refusal, if any. Errors reading the settings refuse nothing.
func StartupVersionPolicy(current string) string {
	if _, ok := parseVersion(current); !ok {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	u, err := ReadUpdaterSettings(ctx, "")
	if err != nil {
		return ""
	}
	return VersionPolicy(current, u)
}

// updateBlocked is Claude Code's check of an update target against
// minimumVersion and the organization's requiredMaximumVersion: why the
// update to target is skipped, or "".
func updateBlocked(target string, u *UpdaterSettings) string {
	if u == nil {
		return ""
	}
	if m := u.MinimumVersion; m != "" {
		if ge, ok := atLeast(target, m); ok && !ge {
			return fmt.Sprintf("below your minimumVersion setting (%s)", m)
		}
	}
	if m := u.RequiredMaximumVersion; m != "" {
		if le, ok := atMost(target, m); ok && !le {
			return fmt.Sprintf("above your organization's requiredMaximumVersion (%s)", m)
		}
	}
	return ""
}

// mirrorBase checks downloadsMirrorUrl: sxh downloads its releases from
// the mirror (the layout of the GitHub releases site) instead of
// GitHub. Claude Code accepts only Anthropic's government mirror; sxh,
// which has no such mirror, accepts any https URL.
func mirrorBase(u *UpdaterSettings) (string, error) {
	if u == nil || u.DownloadsMirrorURL == "" {
		return "", nil
	}
	if !strings.HasPrefix(u.DownloadsMirrorURL, "https://") {
		return "", plain("Your organization's downloadsMirrorUrl setting must be an https URL. Ask your admin to correct it.")
	}
	return strings.TrimRight(u.DownloadsMirrorURL, "/"), nil
}
