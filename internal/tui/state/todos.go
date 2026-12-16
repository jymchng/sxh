package state

import (
	"encoding/json"
	"time"
)

// The session todo list (docs/protocol/workspace.md, feature todos): the
// model replaces the whole list with TodoWrite; the daemon persists a
// todo_list item and emits todo.updated {turn_id, item_id, todos}.
// session.todos returns the latest list.

// Todo statuses.
const (
	TodoPending    = "pending"
	TodoInProgress = "in_progress"
	TodoCompleted  = "completed"
)

// Todo is one checklist entry.
type Todo struct {
	ID         string `json:"id"`
	Content    string `json:"content"`
	ActiveForm string `json:"active_form"`
	Status     string `json:"status"`
}

// TodoList is the latest list. Known is false until the daemon reported
// one (an empty list is a known, empty list).
type TodoList struct {
	Todos     []Todo    `json:"todos"`
	ItemID    string    `json:"item_id,omitempty"`
	TurnID    string    `json:"turn_id,omitempty"`
	UpdatedAt time.Time `json:"updated_at,omitempty"`
	Known     bool      `json:"-"`
	Seq       int64     `json:"-"` // durable sequence (or item seq) it came from
	Rev       int64     `json:"-"`
}

// Done counts completed items.
func (l TodoList) Done() int {
	n := 0
	for _, t := range l.Todos {
		if t.Status == TodoCompleted {
			n++
		}
	}
	return n
}

// Open reports whether any item is not completed.
func (l TodoList) Open() bool { return len(l.Todos) > l.Done() }

// current applies Claude Code's rule: a list whose items are all completed
// is cleared (daemons before the rule still send the finished list).
func current(todos []Todo) []Todo {
	for _, t := range todos {
		if t.Status != TodoCompleted {
			return todos
		}
	}
	return []Todo{}
}

const extTodos = "todos"

// Todos returns the session's todo list.
func Todos(s *Session) TodoList {
	l, _ := s.Ext(extTodos).(TodoList)
	return l
}

// SeedTodos applies a session.todos result unless a newer list already
// arrived through events (the RPC raced the stream).
func SeedTodos(s *Session, l TodoList) Change {
	cur := Todos(s)
	if cur.Known && (cur.ItemID == l.ItemID || cur.Seq > 0) {
		return Change{}
	}
	l.Known = true
	l.Todos = current(l.Todos)
	l.Rev = s.nextRev()
	s.SetExt(extTodos, l)
	return Change{Session: true}
}

func init() {
	Register("todo.updated", reduceTodos)
	RegisterLoadHook(loadTodos)
	RegisterPrependHook(func(s *Session, p Page) {
		if !Todos(s).Known {
			// No list in the loaded items yet: the newest of the page.
			loadTodos(s, Snapshot{Items: p.Items})
		}
	})
}

func reduceTodos(s *Session, e Event) Change {
	var p TodoList
	if e.Decode(&p) != nil {
		return Change{}
	}
	p.Todos = current(p.Todos)
	p.Known = true
	p.Seq = e.Sequence
	p.UpdatedAt = e.At()
	p.Rev = s.nextRev()
	s.SetExt(extTodos, p)
	return Change{Session: true}
}

// loadTodos seeds the list from the newest todo_list item of a snapshot.
func loadTodos(s *Session, snap Snapshot) {
	var best *Item
	for i := range snap.Items {
		it := &snap.Items[i]
		if it.Type == ItemTodoList && (best == nil || it.Seq >= best.Seq) {
			best = it
		}
	}
	if best == nil {
		s.SetExt(extTodos, TodoList{})
		return
	}
	var c struct {
		Todos []Todo `json:"todos"`
	}
	_ = json.Unmarshal(best.Content, &c)
	s.SetExt(extTodos, TodoList{Todos: current(c.Todos), ItemID: best.ID, TurnID: best.TurnID, UpdatedAt: best.CreatedAt,
		Known: true, Seq: best.Seq, Rev: s.nextRev()})
}
