package credstore

import (
	"context"
	"encoding/json"
	"errors"
)

// Plugin secrets: the values of plugin options marked sensitive (plugin.json
// userConfig, and the user_config of a plugin's MCPB servers), kept out of
// the settings files as Claude Code 2.1.351 keeps them in its credentials
// store under "pluginSecrets" (capture cc-2.1.351/r2-plugopts): one JSON
// object {"<plugin id>": {"<key>": "<value>"}, "<plugin id>/<server>": {…}},
// stored as one item of the platform's backend (Keychain or secret service
// item "sxh-plugin-secrets", with the directory hash of ServiceName), or as
// the "pluginSecrets" member of credentials.json.

// pluginSecretsItem is the item's name among the providers' keys: "/"
// never appears in a provider's name (ValidProvider).
const pluginSecretsItem = "/pluginSecrets"

// filePluginSecrets is the member of credentials.json.
const filePluginSecrets = "pluginSecrets"

// PluginSecrets is the stored plugin secrets, by plugin id (or
// "<plugin id>/<server>") and key; an empty map when none are stored.
func (s *Store) PluginSecrets(ctx context.Context) (map[string]map[string]string, error) {
	out := map[string]map[string]string{}
	st, err := s.Lookup(ctx, pluginSecretsItem)
	if st.Key == "" {
		return out, err
	}
	if json.Unmarshal([]byte(st.Key), &out) != nil {
		return map[string]map[string]string{}, errors.New("the stored plugin secrets are not valid JSON")
	}
	return out, nil
}

// SetPluginSecrets replaces the stored plugin secrets (an empty map
// removes the item). It returns a warning when the primary backend
// failed and the file took them.
func (s *Store) SetPluginSecrets(ctx context.Context, all map[string]map[string]string) (warning string, err error) {
	for k, v := range all {
		if len(v) == 0 {
			delete(all, k)
		}
	}
	if len(all) == 0 {
		_, err := s.Delete(ctx, pluginSecretsItem)
		return "", err
	}
	b, err := json.Marshal(all)
	if err != nil {
		return "", err
	}
	_, warning, err = s.set(ctx, pluginSecretsItem, string(b), "")
	return warning, err
}
