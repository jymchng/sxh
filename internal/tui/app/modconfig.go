package app

import (
	"encoding/json"
	"time"

	tea "charm.land/bubbletea/v2"

	cfgdlg "github.com/sxh-io/sxh/internal/tui/dialogs/config"
	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// The /config rows and the session's hooks modules (docs/protocol/mods.md,
// area 2): the rows go to the daemon (config.rows) so config.describe can
// hide or relabel them and a plugin's $.config.list sees them; while a
// mod hooks config.set, a change made here asks config.check first.

const gateModsConfig = "mods_config"

type modsConfig struct {
	sid       string
	described map[string]describedRow
	setHooked bool
}

type describedRow struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Hidden      bool   `json:"hidden"`
}

type wireRow struct {
	Key         string          `json:"key"`
	Label       string          `json:"label"`
	Description string          `json:"description,omitempty"`
	Kind        string          `json:"kind"`
	Options     []string        `json:"options,omitempty"`
	Value       json.RawMessage `json:"value"`
	IsLocked    bool            `json:"is_locked,omitempty"`
	Scope       string          `json:"scope,omitempty"`
	Setting     string          `json:"setting,omitempty"`
}

// wireKind is a row's kind in the mods' words ("" for a row that holds
// no value, such as a submenu).
func wireKind(k cfgdlg.Kind) string {
	switch k {
	case cfgdlg.Bool:
		return "boolean"
	case cfgdlg.Enum, cfgdlg.Menu:
		return "choice"
	case cfgdlg.Text:
		return "text"
	}
	return ""
}

func wireValue(kind, v string) json.RawMessage {
	var x any = v
	if kind == "boolean" {
		x = v == cfgdlg.On
	}
	b, _ := json.Marshal(x)
	return b
}

// valueText is a value config.check answered, as the row writes it.
func valueText(kind string, raw json.RawMessage) (string, bool) {
	if kind == "boolean" {
		var b bool
		if json.Unmarshal(raw, &b) != nil {
			return "", false
		}
		return cfgdlg.OnOff(b), true
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return "", false
	}
	return s, true
}

// pushConfigRows sends the rows to the daemon (config.rows).
func (m *Model) pushConfigRows() tea.Cmd {
	if !m.gate(gateModsConfig) || m.sid() == "" || m.o.Link == nil {
		return nil
	}
	var rows []wireRow
	for _, r := range configRows() {
		if r.hidden != nil && r.hidden(m) {
			continue
		}
		s := m.setting(r)
		kind := wireKind(s.Kind)
		if kind == "" {
			continue
		}
		w := wireRow{Key: r.id, Label: s.Label, Kind: kind, Value: wireValue(kind, s.Value), IsLocked: s.Locked != ""}
		if kind == "choice" {
			for _, o := range s.Options {
				w.Options = append(w.Options, o.Value)
			}
		}
		// The daemon writes a plain settings key; a row the client
		// writes or applies itself stays the client's.
		if r.write == nil && r.apply == nil && r.value == nil && r.id != "model" && r.pref.Place != prefs.Global && len(r.pref.Path) > 0 {
			w.Scope, w.Setting = "user", r.pref.Name()
			if r.pref.Place == prefs.Local {
				w.Scope = "local"
			}
		}
		rows = append(rows, w)
	}
	sid := m.sid()
	return call(m, "config.rows", map[string]any{"session_id": sid, "rows": rows}, func(m *Model, res struct {
		Rows      []describedRow `json:"rows"`
		SetHooked bool           `json:"set_hooked"`
	}, err error) tea.Cmd {
		if err != nil {
			return nil
		}
		st := feature[modsConfig](m, "modsconfig")
		st.sid, st.setHooked, st.described = sid, res.SetHooked, map[string]describedRow{}
		for _, r := range res.Rows {
			st.described[r.Key] = r
		}
		m.refreshSettings()
		return nil
	})
}

// describedSettings applies config.describe to the Config tab's rows.
func (m *Model) describedSettings(rows []cfgdlg.Setting) []cfgdlg.Setting {
	st := feature[modsConfig](m, "modsconfig")
	if st.sid != m.sid() || len(st.described) == 0 {
		return rows
	}
	out := rows[:0:0]
	for _, s := range rows {
		if d, ok := st.described[s.Key]; ok {
			if d.Hidden {
				continue
			}
			if d.Label != "" {
				s.Label = d.Label
			}
		}
		out = append(out, s)
	}
	return out
}

// modsConfigSet asks config.check before a change made in the menu;
// asked is false when no mod hooks config.set.
func (m *Model) modsConfigSet(r configRow, v string) (tea.Cmd, bool) {
	st := feature[modsConfig](m, "modsconfig")
	kind := wireKind(m.setting(r).Kind)
	if !st.setHooked || st.sid != m.sid() || kind == "" {
		return nil, false
	}
	return call(m, "config.check", map[string]any{"session_id": m.sid(), "key": r.id, "value": wireValue(kind, v)}, func(m *Model, res struct {
		Value json.RawMessage `json:"value"`
		Deny  string          `json:"deny"`
	}, err error) tea.Cmd {
		switch {
		case err != nil:
			m.toasts.Show(r.label+": "+err.Error(), m.now, 5*time.Second)
			return nil
		case res.Deny != "":
			m.toasts.Show(r.label+" not changed: "+res.Deny, m.now, 5*time.Second)
			m.refreshSettings()
			return nil
		}
		val, ok := valueText(kind, res.Value)
		if !ok {
			val = v
		}
		before := m.rowValue(r)
		cmd := m.setRow(r, val)
		m.noteConfigChange(r.id, m.configChangeLine(r, before, val))
		m.refreshSettings()
		return cmd
	}), true
}
