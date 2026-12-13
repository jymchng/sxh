package market

import (
	"encoding/json"

	"github.com/sxh-io/sxh/internal/settings"
)

// FileSettings is Settings over the settings files of a store and one
// project folder.
type FileSettings struct {
	Store   *settings.Store
	Project string
}

// NewFileSettings reads the settings files of this machine and of a
// project folder ("" = none).
func NewFileSettings(project string) *FileSettings {
	return &FileSettings{Store: settings.NewStore(settings.ResolvePaths(), nil, ""), Project: project}
}

func (f *FileSettings) path(scope string) string {
	return f.Store.PathFor(settings.Scope(scope), f.Project)
}

// Record implements Settings.
func (f *FileSettings) Record(scope, key string) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	p := f.path(scope)
	if p == "" {
		return out
	}
	raw, ok, err := settings.Member(p, key)
	if (err != nil || !ok) && key == KeyExtraKnown {
		// "additionalMarketplaces" is read exactly as
		// extraKnownMarketplaces; a file that sets both keeps the
		// canonical key (AliasIgnored).
		raw, ok, err = settings.Member(p, keyExtraKnownAlias)
	}
	if err != nil || !ok {
		return out
	}
	_ = json.Unmarshal(raw, &out)
	return out
}

// ExtraKnownAliasWarning is Claude Code's warning for a settings file
// that sets both extraKnownMarketplaces and its alias.
const ExtraKnownAliasWarning = `"additionalMarketplaces" is an alias for "extraKnownMarketplaces" and this file sets both; the "additionalMarketplaces" value was ignored. Use only "extraKnownMarketplaces".`

// AliasIgnored returns the settings files (scope order user, project,
// local, managed) that set both extraKnownMarketplaces and
// additionalMarketplaces: the alias's value is ignored there.
func (f *FileSettings) AliasIgnored() []string {
	var out []string
	for _, scope := range []string{ScopeUser, ScopeProject, ScopeLocal, ScopeManaged} {
		p := f.path(scope)
		if p == "" {
			continue
		}
		_, a, errA := settings.Member(p, KeyExtraKnown)
		_, b, errB := settings.Member(p, keyExtraKnownAlias)
		if errA == nil && errB == nil && a && b {
			out = append(out, p)
		}
	}
	return out
}

// SetEntry implements Settings.
func (f *FileSettings) SetEntry(scope, key, entry string, value any) error {
	if value == nil {
		_, err := f.Store.Update(f.Project, settings.Scope(scope), key+"."+entry, settings.OpUnset, nil)
		return err
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = f.Store.Update(f.Project, settings.Scope(scope), key+"."+entry, settings.OpSet, raw)
	return err
}

// ManagedList implements Settings.
func (f *FileSettings) ManagedList(key string) ([]json.RawMessage, bool) {
	p := f.path(ScopeManaged)
	if p == "" {
		return nil, false
	}
	names := []string{key}
	if key == KeyStrictKnown {
		names = append(names, keyStrictKnownAlias)
	}
	for _, n := range names {
		raw, ok, err := settings.Member(p, n)
		if err != nil || !ok {
			continue
		}
		var list []json.RawMessage
		if json.Unmarshal(raw, &list) == nil {
			return list, true
		}
	}
	return nil, false
}

// KeyPluginTrustMessage is the managed setting whose text Claude Code
// appends to the plugin trust warning shown before an installation.
const KeyPluginTrustMessage = "pluginTrustMessage"

// ManagedString returns a string key of the managed settings ("" when
// unset or not a string).
func (f *FileSettings) ManagedString(key string) string {
	p := f.path(ScopeManaged)
	if p == "" {
		return ""
	}
	raw, ok, err := settings.Member(p, key)
	if err != nil || !ok {
		return ""
	}
	var v string
	_ = json.Unmarshal(raw, &v)
	return v
}
