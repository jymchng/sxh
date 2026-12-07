// Package prefstest serves settings.get and settings.update to tests
// from the daemon's own settings store, over files in a temporary
// directory: a preference written in a test goes through the same
// registry, validation and file writer as in sxh-daemon.
package prefstest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// Daemon is the settings side of a daemon.
type Daemon struct {
	// Home is the user directory (~/.sxh) and Workspace the project.
	Home, Workspace string
	// Trusted says whether the project and local files load.
	Trusted bool
	// SessionID is the only session settings.update accepts.
	SessionID string
	Store     *settings.Store
	// Updates records the settings.update calls.
	Updates []Update
}

// Update is one settings.update call.
type Update struct {
	Scope, Key, Op string
	Value          json.RawMessage
}

// New builds a daemon whose user file is home/settings.json. Both
// directories are created.
func New(t testing.TB, home, workspace string) *Daemon {
	t.Helper()
	for _, d := range []string{home, workspace} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	st := settings.NewStore(settings.Paths{User: filepath.Join(home, sxhhome.SettingsFile)}, nil, filepath.Dir(home))
	return &Daemon{Home: home, Workspace: workspace, Trusted: true, SessionID: "ses-1", Store: st}
}

// Layout is the layout of the user directory (its global state file is
// inside it).
func (d *Daemon) Layout() sxhhome.Layout { return sxhhome.At(d.Home) }

// UserFile, LocalFile and GlobalFile are the files preferences go to.
func (d *Daemon) UserFile() string   { return filepath.Join(d.Home, sxhhome.SettingsFile) }
func (d *Daemon) LocalFile() string  { return settings.LocalPath(d.Workspace) }
func (d *Daemon) GlobalFile() string { return d.Layout().GlobalFile() }

func (d *Daemon) view() *dto.SettingsView {
	d.Store.Refresh()
	return dto.FromSettings(d.Store.Snapshot(d.Workspace, d.Trusted), d.SessionID, false)
}

// Get answers settings.get.
func (d *Daemon) Get(params any) (any, error) { return d.view(), nil }

// Update answers settings.update.
func (d *Daemon) Update(params any) (any, error) {
	raw, _ := json.Marshal(params)
	var p struct {
		SessionID string          `json:"session_id"`
		Scope     string          `json:"scope"`
		Key       string          `json:"key"`
		Op        string          `json:"op"`
		Value     json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	if p.SessionID != d.SessionID {
		return nil, errors.New("unknown session")
	}
	scope, err := settings.ParseScope(p.Scope)
	if err != nil {
		return nil, err
	}
	if p.Op == "" {
		p.Op = "set"
	}
	d.Updates = append(d.Updates, Update{Scope: p.Scope, Key: p.Key, Op: p.Op, Value: p.Value})
	res, err := d.Store.Update(d.Workspace, scope, p.Key, settings.Op(p.Op), p.Value)
	if err != nil {
		return nil, err
	}
	return map[string]any{"scope": p.Scope, "path": res.Path, "key": p.Key, "changed": res.Changed, "settings": d.view()}, nil
}

// Call implements prefs.Caller for the two settings methods.
func (d *Daemon) Call(ctx context.Context, method string, params, result any) error {
	var (
		out any
		err error
	)
	switch method {
	case "settings.get":
		out, err = d.Get(params)
	case "settings.update":
		out, err = d.Update(params)
	default:
		return fmt.Errorf("prefstest: no method %s", method)
	}
	if err != nil || result == nil {
		return err
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, result)
}

// ReadJSON reads a JSON object file ({} when missing).
func ReadJSON(t testing.TB, path string) map[string]any {
	t.Helper()
	out := map[string]any{}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return out
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%s does not parse: %v\n%s", path, err, raw)
	}
	return out
}

// SetManaged gives the daemon a managed policy file with body (in the
// home directory, for tests).
func (d *Daemon) SetManaged(t testing.TB, body string) {
	t.Helper()
	p := filepath.Join(d.Home, "managed-settings.json")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	d.Store = settings.NewStore(settings.Paths{User: d.UserFile(), Managed: p}, nil, filepath.Dir(d.Home))
}
