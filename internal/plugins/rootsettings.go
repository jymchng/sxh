package plugins

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// RootSettingsName is the settings file a plugin may ship at its root.
// Claude Code merges the files of the enabled plugins into the lowest
// settings layer (2.1.337 `store.pluginBase`, below the user file);
// only its `agent` and `subagentStatusLine` keys are honoured there
// (internal/settings: the plugin base).
const RootSettingsName = "settings.json"

// maxRootSettings bounds a plugin's settings.json.
const maxRootSettings = 1 << 20

// RootSettings reads the settings.json at a plugin's root. ok is false
// when the plugin ships none, or it is not a JSON object.
func RootSettings(dir string) (path string, data []byte, ok bool) {
	path = filepath.Join(dir, RootSettingsName)
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > maxRootSettings {
		return path, nil, false
	}
	data, err = os.ReadFile(path)
	if err != nil {
		return path, nil, false
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(data, &obj) != nil || obj == nil {
		return path, nil, false
	}
	return path, data, true
}
