package plugins

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/envx"
)

// UserPluginsDir is the user's plugins folder (installed_plugins.json,
// known_marketplaces.json, cache/, marketplaces/, data/): <user
// dir>/plugins, or the folder CLAUDE_CODE_PLUGIN_CACHE_DIR
// (SXH_PLUGIN_CACHE_DIR) names in the environment of the process, as in
// Claude Code ("the plugins folder that CLAUDE_CODE_PLUGIN_CACHE_DIR
// names"). A leading "~/" is the home folder; a relative path is taken
// from the working folder.
func UserPluginsDir(userDir string) string {
	if v, _ := envx.Lookup("CLAUDE_CODE_PLUGIN_CACHE_DIR"); strings.TrimSpace(v) != "" {
		v = strings.TrimSpace(v)
		if v == "~" || strings.HasPrefix(v, "~/") {
			if home, err := os.UserHomeDir(); err == nil {
				v = filepath.Join(home, strings.TrimPrefix(v, "~"))
			}
		}
		if abs, err := filepath.Abs(v); err == nil {
			return abs
		}
		return filepath.Clean(v)
	}
	if userDir == "" {
		return ""
	}
	return filepath.Join(userDir, "plugins")
}
