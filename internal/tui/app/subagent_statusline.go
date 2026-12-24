package app

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/statusline"
)

// subagentStatusLine (deprecated in Claude Code 2.1.337, still applied
// there): a command that gets the agent panel's rows as JSON on stdin
// ({session_id, cwd, columns, tasks:[{id, name, type, agentType,
// status, description, label, startTime, model}]}) and prints one JSON
// line {id, content} per row it decorates; content replaces the row's
// text. It runs 300 ms after the rows change and every 5 s while there
// are rows, under the statusLine hook policy.

const (
	subStatusFirst   = 300 * time.Millisecond
	subStatusEvery   = 5 * time.Second
	subStatusTimeout = 5 * time.Second
	subStatusNotice  = "subagentStatusLine is deprecated in favor of mods and will stop working in a future release"
)

type subStatusState struct {
	deco    map[string]string
	running bool
	next    time.Time
	rowsKey string
	warned  bool
}

func subStatus(m *Model) *subStatusState { return feature[subStatusState](m, "subagent_statusline") }

type subStatusTask struct {
	ID          string `json:"id"`
	Name        string `json:"name,omitempty"`
	Type        string `json:"type"`
	AgentType   string `json:"agentType,omitempty"`
	Status      string `json:"status"`
	Description string `json:"description,omitempty"`
	Label       string `json:"label,omitempty"`
	StartTime   int64  `json:"startTime,omitempty"`
	Model       string `json:"model,omitempty"`
}

func init() {
	RegisterDeadlineHook(func(m *Model) time.Time {
		if m.subStatusCommand() == "" {
			return time.Time{}
		}
		m.subStatusSchedule()
		return subStatus(m).next
	})
	RegisterFrameHook(func(m *Model) tea.Cmd { return m.subStatusFire() })
}

// subStatusCommand is the command of the setting ("" = none).
func (m *Model) subStatusCommand() string {
	raw := m.hookCommandSetting(prefs.SubagentStatusLine)
	var c struct {
		Type    string `json:"type"`
		Command string `json:"command"`
	}
	if json.Unmarshal(raw, &c) != nil || c.Type != "command" {
		return ""
	}
	return strings.TrimSpace(c.Command)
}

// subStatusSchedule moves the next run 300 ms ahead when the rows
// changed.
func (m *Model) subStatusSchedule() {
	st := subStatus(m)
	rows := m.panelAgents()
	var ids []string
	for _, a := range rows {
		ids = append(ids, a.ChildID+":"+a.Status)
	}
	key := strings.Join(ids, ",")
	if key != st.rowsKey {
		st.rowsKey = key
		if len(rows) == 0 {
			st.deco, st.next = nil, time.Time{}
			return
		}
		if st.next.IsZero() || st.next.Sub(m.now) > subStatusFirst {
			st.next = m.now.Add(subStatusFirst)
		}
	}
}

func (m *Model) subStatusFire() tea.Cmd {
	command := m.subStatusCommand()
	st := subStatus(m)
	if command == "" {
		st.deco = nil
		return nil
	}
	if !st.warned {
		st.warned = true
		m.toasts.Show(subStatusNotice, m.now, 6*time.Second)
	}
	m.subStatusSchedule()
	if st.running || st.next.IsZero() || m.now.Before(st.next) {
		return nil
	}
	rows := m.panelAgents()
	if len(rows) == 0 {
		st.next = time.Time{}
		return nil
	}
	st.running, st.next = true, m.now.Add(subStatusEvery)
	tasks := make([]subStatusTask, 0, len(rows))
	for _, a := range rows {
		t := subStatusTask{ID: a.ChildID, Name: a.Name, Type: "local_agent", AgentType: a.Type, Status: a.Status,
			Description: a.Description, Label: a.Activity, Model: a.Model}
		if t.Label == "" {
			t.Label = a.Description
		}
		if !a.StartedAt.IsZero() {
			t.StartTime = a.StartedAt.UnixMilli()
		}
		tasks = append(tasks, t)
	}
	in, _ := json.Marshal(map[string]any{"session_id": m.sid(), "cwd": m.s.Info().WorkspacePath,
		"columns": max(m.w-6, 0), "tasks": tasks})
	ctx := m.ctx
	return func() tea.Msg {
		deco := runSubStatus(ctx, command, in)
		return later(func(m *Model) tea.Cmd {
			st := subStatus(m)
			st.running = false
			if deco != nil {
				st.deco = deco
			}
			return nil
		})
	}
}

// runSubStatus runs the command; nil when it failed.
func runSubStatus(ctx context.Context, command string, in []byte) map[string]string {
	ctx, cancel := context.WithTimeout(ctx, subStatusTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Stdin = bytes.NewReader(in)
	cmd.WaitDelay = 200 * time.Millisecond
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	deco := map[string]string{}
	for _, l := range strings.Split(string(out), "\n") {
		if strings.TrimSpace(l) == "" {
			continue
		}
		var d struct {
			ID      *string `json:"id"`
			Content *string `json:"content"`
		}
		if json.Unmarshal([]byte(l), &d) != nil || d.ID == nil || d.Content == nil {
			continue
		}
		deco[*d.ID] = statusline.SanitizeOutput(*d.Content)
	}
	return deco
}
