package state

import "time"

// The task list (docs/protocol/workspace.md, feature tasks): Claude Code
// 2.1.337's TaskCreate/TaskUpdate tools keep it in the daemon, which
// emits tasks.updated {task_list_id, tasks} on every change;
// session.tasks returns it.

// Task statuses.
const (
	TaskPending    = "pending"
	TaskInProgress = "in_progress"
	TaskCompleted  = "completed"
)

// Task is one task.
type Task struct {
	ID          string         `json:"id"`
	Subject     string         `json:"subject"`
	Description string         `json:"description"`
	ActiveForm  string         `json:"active_form,omitempty"`
	Owner       string         `json:"owner,omitempty"`
	Status      string         `json:"status"`
	Blocks      []string       `json:"blocks"`
	BlockedBy   []string       `json:"blocked_by"`
	Metadata    map[string]any `json:"metadata,omitempty"`
}

// TaskList is the session's list. Known is false until the daemon
// reported it. CompletedAt records when this client saw each task
// complete (zero: completed before the client saw the list), for Claude
// Code's "recently completed first" order.
type TaskList struct {
	ListID      string               `json:"task_list_id"`
	Tasks       []Task               `json:"tasks"`
	Known       bool                 `json:"-"`
	Seq         int64                `json:"-"`
	Rev         int64                `json:"-"`
	CompletedAt map[string]time.Time `json:"-"`
}

// Visible drops the tasks with metadata._internal, as Claude Code does.
func (l TaskList) Visible() []Task {
	out := make([]Task, 0, len(l.Tasks))
	for _, t := range l.Tasks {
		if internal, _ := t.Metadata["_internal"].(bool); internal {
			continue
		}
		out = append(out, t)
	}
	return out
}

const extTasks = "tasks"

// Tasks returns the session's task list.
func Tasks(s *Session) TaskList {
	l, _ := s.Ext(extTasks).(TaskList)
	return l
}

// SeedTasks applies a session.tasks result unless an event already
// brought the list.
func SeedTasks(s *Session, l TaskList, now time.Time) Change {
	if cur := Tasks(s); cur.Known && cur.Seq > 0 {
		return Change{}
	}
	return setTasks(s, l, 0, time.Time{})
}

func setTasks(s *Session, l TaskList, seq int64, at time.Time) Change {
	prev := Tasks(s)
	done := map[string]time.Time{}
	for _, t := range l.Tasks {
		if t.Status != TaskCompleted {
			continue
		}
		if when, ok := prev.CompletedAt[t.ID]; ok {
			done[t.ID] = when
		} else if prev.Known {
			done[t.ID] = at
		} else {
			done[t.ID] = time.Time{}
		}
	}
	l.CompletedAt = done
	l.Known = true
	l.Seq = seq
	l.Rev = s.nextRev()
	s.SetExt(extTasks, l)
	return Change{Session: true}
}

func init() {
	Register("tasks.updated", func(s *Session, e Event) Change {
		var p TaskList
		if e.Decode(&p) != nil {
			return Change{}
		}
		return setTasks(s, p, e.Sequence, e.At())
	})
}
