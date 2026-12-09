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
	if err != nil || !ok {
		return out
	}
	_ = json.Unmarshal(raw, &out)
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
