package pages

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// The page database: documents addressed by a collection path (an odd
// number of segments) and a document id, stored as JSON files. Claude
// reads and writes it with the Artifact tool's read_db and write_db;
// the page reads and writes it over HTTP (/artifact/<id>/_db/...).

// LocalUser is the id "me" resolves to under data/users/: sxh has one
// user, the daemon's owner.
const LocalUser = "local"

var segRE = regexp.MustCompile(`^[A-Za-z0-9_\-.~:@+]{1,200}$`)

// ValidCollection checks a collection path and resolves data/users/me.
func ValidCollection(c string) (string, error) {
	segs := strings.Split(c, "/")
	if len(segs)%2 == 0 || len(segs) > 15 || len(c) > 1000 {
		return "", fmt.Errorf("collection %q must be an odd number (1-15) of \"/\"-separated segments", c)
	}
	for i, s := range segs {
		if !segRE.MatchString(s) || s == "." || s == ".." {
			return "", fmt.Errorf("collection %q has an invalid segment %q", c, s)
		}
		if i == 2 && segs[0] == "data" && segs[1] == "users" && s == "me" {
			segs[i] = LocalUser
		}
	}
	return strings.Join(segs, "/"), nil
}

// ValidDocID checks a document id.
func ValidDocID(d string) error {
	if !segRE.MatchString(d) || d == "." || d == ".." {
		return fmt.Errorf("doc_id %q is not one path segment of letters, digits, _ - . ~ : @ +", d)
	}
	return nil
}

func (s *Store) docPath(id, coll, doc string) string {
	return filepath.Join(s.pageDir(id), "db", filepath.FromSlash(coll), doc+".json")
}

// Doc is one document.
type Doc struct {
	ID   string         `json:"id"`
	Data map[string]any `json:"data"`
}

// DBGet reads a document (nil when it does not exist).
func (s *Store) DBGet(id, coll, doc string) (*Doc, error) {
	if _, err := s.Get(id); err != nil {
		return nil, err
	}
	coll, err := ValidCollection(coll)
	if err != nil {
		return nil, err
	}
	if err := ValidDocID(doc); err != nil {
		return nil, err
	}
	return s.readDoc(id, coll, doc)
}

func (s *Store) readDoc(id, coll, doc string) (*Doc, error) {
	b, err := os.ReadFile(s.docPath(id, coll, doc))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var data map[string]any
	if err := json.Unmarshal(b, &data); err != nil {
		return nil, err
	}
	return &Doc{ID: doc, Data: data}, nil
}

// Where is a query clause: field, operator, value.
type Where struct {
	Field string
	Op    string
	Value any
}

// Query selects documents of a collection.
type Query struct {
	Where   []Where
	OrderBy string
	Desc    bool
	Limit   int
	Cursor  string
}

// DBList lists (and filters) a collection. next is the cursor of the
// following page ("" at the end; never with OrderBy).
func (s *Store) DBList(id, coll string, q Query) (docs []Doc, next string, err error) {
	if _, err := s.Get(id); err != nil {
		return nil, "", err
	}
	if coll, err = ValidCollection(coll); err != nil {
		return nil, "", err
	}
	if q.Limit <= 0 {
		q.Limit = 100
	}
	if q.Limit > 1000 {
		q.Limit = 1000
	}
	dir := filepath.Join(s.pageDir(id), "db", filepath.FromSlash(coll))
	ents, rerr := os.ReadDir(dir)
	if rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
		return nil, "", rerr
	}
	var names []string
	for _, e := range ents {
		if n, ok := strings.CutSuffix(e.Name(), ".json"); ok && !e.IsDir() {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	var all []Doc
	for _, n := range names {
		d, err := s.readDoc(id, coll, n)
		if err != nil || d == nil {
			continue
		}
		if matches(d.Data, q.Where) {
			all = append(all, *d)
		}
	}
	if q.OrderBy != "" {
		sort.SliceStable(all, func(i, j int) bool {
			c := compare(field(all[i].Data, q.OrderBy), field(all[j].Data, q.OrderBy))
			if q.Desc {
				return c > 0
			}
			return c < 0
		})
		if len(all) > q.Limit {
			all = all[:q.Limit]
		}
		return all, "", nil
	}
	start := 0
	if q.Cursor != "" {
		n, err := strconv.Atoi(q.Cursor)
		if err != nil || n < 0 {
			return nil, "", errors.New("query.cursor is not a cursor this listing gave")
		}
		start = min(n, len(all))
	}
	end := min(start+q.Limit, len(all))
	if end < len(all) {
		next = strconv.Itoa(end)
	}
	return all[start:end], next, nil
}

// Write is one database write.
type Write struct {
	Op         string // set, update, delete
	Collection string
	DocID      string
	Data       map[string]any
}

// DBWrite applies writes in order, all or nothing: every write is
// checked before any is applied.
func (s *Store) DBWrite(id string, ws []Write) error {
	if _, err := s.Get(id); err != nil {
		return err
	}
	if len(ws) > MaxBatchWrites {
		return fmt.Errorf("a batch holds at most %d writes", MaxBatchWrites)
	}
	seen := map[string]bool{}
	for i := range ws {
		w := &ws[i]
		c, err := ValidCollection(w.Collection)
		if err != nil {
			return err
		}
		w.Collection = c
		if err := ValidDocID(w.DocID); err != nil {
			return err
		}
		key := c + "/" + w.DocID
		if seen[key] {
			return fmt.Errorf("document %s is addressed more than once", key)
		}
		seen[key] = true
		switch w.Op {
		case "set":
			if hasDelete(w.Data) {
				return errors.New(`"set" rejects {"__delete__": true}: use "update" to remove a field`)
			}
		case "update":
			if err := checkDeletes(w.Data, false); err != nil {
				return err
			}
		case "delete":
		default:
			return fmt.Errorf("unknown write op %q", w.Op)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	type undo struct {
		path string
		old  []byte
	}
	var undos []undo
	rollback := func() {
		for i := len(undos) - 1; i >= 0; i-- {
			if undos[i].old == nil {
				_ = os.Remove(undos[i].path)
			} else {
				_ = writeAtomic(undos[i].path, undos[i].old)
			}
		}
	}
	for _, w := range ws {
		p := s.docPath(id, w.Collection, w.DocID)
		old, _ := os.ReadFile(p)
		undos = append(undos, undo{p, old})
		switch w.Op {
		case "delete":
			if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
				rollback()
				return err
			}
			continue
		case "update":
			cur := map[string]any{}
			if old != nil {
				_ = json.Unmarshal(old, &cur)
			}
			w.Data = merge(cur, w.Data)
		}
		b, err := json.MarshalIndent(w.Data, "", "  ")
		if err == nil {
			err = os.MkdirAll(filepath.Dir(p), 0o700)
		}
		if err == nil {
			err = writeAtomic(p, b)
		}
		if err != nil {
			rollback()
			return err
		}
	}
	return nil
}

func isDelete(v any) bool {
	m, ok := v.(map[string]any)
	return ok && len(m) == 1 && m["__delete__"] == true
}

func hasDelete(v any) bool {
	switch x := v.(type) {
	case map[string]any:
		if isDelete(x) {
			return true
		}
		for _, e := range x {
			if hasDelete(e) {
				return true
			}
		}
	case []any:
		for _, e := range x {
			if hasDelete(e) {
				return true
			}
		}
	}
	return false
}

// checkDeletes refuses a delete marker inside an array.
func checkDeletes(v any, inArray bool) error {
	switch x := v.(type) {
	case map[string]any:
		if isDelete(x) && inArray {
			return errors.New(`{"__delete__": true} is rejected inside arrays`)
		}
		for _, e := range x {
			if err := checkDeletes(e, false); err != nil {
				return err
			}
		}
	case []any:
		for _, e := range x {
			if err := checkDeletes(e, true); err != nil {
				return err
			}
		}
	}
	return nil
}

// merge applies an update: nested objects merge, delete markers remove.
func merge(cur, upd map[string]any) map[string]any {
	for k, v := range upd {
		if isDelete(v) {
			delete(cur, k)
			continue
		}
		if um, ok := v.(map[string]any); ok {
			if cm, ok := cur[k].(map[string]any); ok {
				cur[k] = merge(cm, um)
				continue
			}
			cur[k] = merge(map[string]any{}, um)
			continue
		}
		cur[k] = v
	}
	return cur
}

func field(d map[string]any, name string) any {
	var v any = d
	for _, p := range strings.Split(name, ".") {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[p]
	}
	return v
}

func compare(a, b any) int {
	af, aok := a.(float64)
	bf, bok := b.(float64)
	if aok && bok {
		switch {
		case af < bf:
			return -1
		case af > bf:
			return 1
		}
		return 0
	}
	as, bs := fmt.Sprint(a), fmt.Sprint(b)
	if a == nil {
		as = ""
	}
	if b == nil {
		bs = ""
	}
	return strings.Compare(as, bs)
}

func matches(d map[string]any, where []Where) bool {
	for _, w := range where {
		v := field(d, w.Field)
		ok := false
		switch w.Op {
		case "eq", "==":
			ok = reflect.DeepEqual(v, w.Value)
		case "ne", "!=":
			ok = !reflect.DeepEqual(v, w.Value)
		case "lt", "<":
			ok = v != nil && compare(v, w.Value) < 0
		case "lte", "<=":
			ok = v != nil && compare(v, w.Value) <= 0
		case "gt", ">":
			ok = v != nil && compare(v, w.Value) > 0
		case "gte", ">=":
			ok = v != nil && compare(v, w.Value) >= 0
		case "in", "not-in":
			list, _ := w.Value.([]any)
			found := false
			for _, x := range list {
				if reflect.DeepEqual(v, x) {
					found = true
				}
			}
			ok = found == (w.Op == "in")
		case "array-contains":
			list, _ := v.([]any)
			for _, x := range list {
				if reflect.DeepEqual(x, w.Value) {
					ok = true
				}
			}
		}
		if !ok {
			return false
		}
	}
	return true
}
