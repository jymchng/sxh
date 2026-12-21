package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/sxh-io/sxh/internal/settings"
)

// updaterSettingsCommand is the hidden command `sxh install` and `sxh
// update` run to read Claude Code's updater settings: the client links
// no daemon package (ARCH-01), and installing needs no running daemon.
// It prints, as JSON, autoUpdatesChannel and minimumVersion (user and
// managed settings) and requiredMinimumVersion, requiredMaximumVersion
// and downloadsMirrorUrl (managed settings only, as their schema says):
//
//	sxh-daemon updater-settings
//	sxh-daemon updater-settings --save-channel <latest|stable>
//
// --save-channel writes autoUpdatesChannel to the user settings first
// (`sxh install stable|latest` does, as Claude Code's install does).
const updaterSettingsCommand = "updater-settings"

type updaterOutput struct {
	AutoUpdatesChannel     string `json:"autoUpdatesChannel,omitempty"`
	MinimumVersion         string `json:"minimumVersion,omitempty"`
	RequiredMinimumVersion string `json:"requiredMinimumVersion,omitempty"`
	RequiredMaximumVersion string `json:"requiredMaximumVersion,omitempty"`
	DownloadsMirrorURL     string `json:"downloadsMirrorUrl,omitempty"`
	// Env holds DISABLE_AUTOUPDATER and DISABLE_UPDATES from the
	// settings files' env (Claude Code applies both from settings,
	// before the auto-updater checks them).
	Env map[string]string `json:"env,omitempty"`
}

func updaterSettings(args []string, stdout, stderr io.Writer) int {
	home, _ := os.UserHomeDir()
	st := settings.NewStore(settings.ResolvePaths(), nil, home)
	if len(args) == 2 && args[0] == "--save-channel" {
		raw, _ := json.Marshal(args[1])
		if _, err := st.Update("", settings.ScopeUser, "autoUpdatesChannel", settings.OpSet, raw); err != nil {
			fmt.Fprintln(stderr, "sxh-daemon:", err)
			return 1
		}
	}
	snap := st.Snapshot("", false)
	managed := func(key string) string {
		if v, sc := snap.String(key); sc == settings.ScopeManaged {
			return v
		}
		return ""
	}
	var out updaterOutput
	out.AutoUpdatesChannel, _ = snap.String("autoUpdatesChannel")
	out.MinimumVersion, _ = snap.String("minimumVersion")
	out.RequiredMinimumVersion = managed("requiredMinimumVersion")
	out.RequiredMaximumVersion = managed("requiredMaximumVersion")
	out.DownloadsMirrorURL = managed("downloadsMirrorUrl")
	for k, v := range snap.Map(settings.KeyEnv) {
		if k == "DISABLE_AUTOUPDATER" || k == "DISABLE_UPDATES" {
			if out.Env == nil {
				out.Env = map[string]string{}
			}
			out.Env[k] = v
		}
	}
	b, err := json.Marshal(out)
	if err != nil {
		fmt.Fprintln(stderr, "sxh-daemon:", err)
		return 1
	}
	fmt.Fprintln(stdout, string(b))
	return 0
}
