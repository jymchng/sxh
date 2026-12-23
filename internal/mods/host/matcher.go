package host

import (
	"fmt"
	"strings"
	"sync"

	"github.com/dlclark/regexp2/v2"

	"github.com/sxh-io/sxh/internal/jsrt"
)

// matchDepth is how many object or array levels a matcher may narrow
// through (NarrowDepth).
const matchDepth = 8

// Matcher is a compiled `on` matcher: a deep partial of e whose fields
// are literals, arrays of allowed values, RegExps or nested objects.
type Matcher struct {
	raw *jsrt.Object
}

// CompileMatcher checks a matcher's depth and its RegExps.
func CompileMatcher(v Value) (*Matcher, error) {
	o, ok := v.(*jsrt.Object)
	if !ok {
		return nil, fmt.Errorf("a matcher is an object of the fields to match")
	}
	if err := checkMatcher(o, 1); err != nil {
		return nil, err
	}
	return &Matcher{raw: o}, nil
}

func checkMatcher(v Value, depth int) error {
	switch x := v.(type) {
	case *jsrt.Object:
		if depth > matchDepth {
			return fmt.Errorf("a matcher nests deeper than %d levels", matchDepth)
		}
		for _, k := range x.Keys {
			if err := checkMatcher(x.Values[k], depth+1); err != nil {
				return err
			}
		}
	case []any:
		if depth > matchDepth+1 {
			return fmt.Errorf("a matcher nests deeper than %d levels", matchDepth)
		}
		for _, e := range x {
			if err := checkMatcher(e, depth); err != nil {
				return err
			}
		}
	case *jsrt.RegExp:
		if _, err := compileRE(x); err != nil {
			return err
		}
	}
	return nil
}

// Has reports whether the matcher names a top-level key.
func (m *Matcher) Has(key string) bool {
	if m == nil {
		return false
	}
	_, ok := m.raw.Get(key)
	return ok
}

// Get returns a top-level key's pattern.
func (m *Matcher) Get(key string) (Value, bool) {
	if m == nil {
		return nil, false
	}
	return m.raw.Get(key)
}

// Value is the matcher as data (validate's `{command=tally}` text).
func (m *Matcher) Value() *jsrt.Object {
	if m == nil {
		return nil
	}
	return m.raw
}

// String renders the matcher as `plugin validate` prints it:
// `{command=tally}`.
func (m *Matcher) String() string {
	if m == nil {
		return ""
	}
	var parts []string
	for _, k := range m.raw.Keys {
		parts = append(parts, k+"="+showPattern(m.raw.Values[k]))
	}
	return "{" + strings.Join(parts, ",") + "}"
}

func showPattern(v Value) string {
	switch x := v.(type) {
	case string:
		return x
	case *jsrt.RegExp:
		return "/" + x.Source + "/" + x.Flags
	case []any:
		var p []string
		for _, e := range x {
			p = append(p, showPattern(e))
		}
		return strings.Join(p, "|")
	case *jsrt.Object:
		var p []string
		for _, k := range x.Keys {
			p = append(p, k+"="+showPattern(x.Values[k]))
		}
		return "{" + strings.Join(p, ",") + "}"
	case nil:
		return "null"
	default:
		return fmt.Sprint(x)
	}
}

// Match reports whether e matches.
func (m *Matcher) Match(e Value) bool {
	if m == nil {
		return true
	}
	return matchObject(m.raw, e, true)
}

func matchObject(m *jsrt.Object, e Value, top bool) bool {
	for _, k := range m.Keys {
		pv := m.Values[k]
		ev, has := jsrt.Field(e, k)
		if top && k == "plugin" {
			if s, ok := pv.(string); ok && s == "*" {
				if !has {
					return false
				}
				continue
			}
		}
		if !matchValue(pv, ev, has) {
			return false
		}
	}
	return true
}

func matchValue(pv, ev Value, has bool) bool {
	switch p := pv.(type) {
	case []any:
		for _, alt := range p {
			if matchValue(alt, ev, has) {
				return true
			}
		}
		return false
	case jsrt.Undefined:
		if !has {
			return true
		}
		_, u := ev.(jsrt.Undefined)
		return u
	}
	if !has {
		return false
	}
	if arr, ok := ev.([]any); ok {
		for _, el := range arr {
			if matchValue(pv, el, true) {
				return true
			}
		}
		return false
	}
	switch p := pv.(type) {
	case *jsrt.RegExp:
		s, ok := ev.(string)
		if !ok {
			return false
		}
		re, err := compileRE(p)
		if err != nil {
			return false
		}
		// Past jsrt.RegexpLimit nobody knows whether it matches: the hook
		// runs, so that a text made to be slow gets past no guard.
		hit, err := re.MatchString(s)
		return hit || err != nil
	case *jsrt.Object:
		switch ev.(type) {
		case *jsrt.Object, map[string]any:
			return matchObject(p, ev, false)
		}
		return false
	default:
		return equalScalar(pv, ev)
	}
}

func equalScalar(a, b Value) bool {
	switch x := a.(type) {
	case nil:
		return b == nil
	case float64:
		switch y := b.(type) {
		case float64:
			return x == y
		case int:
			return x == float64(y)
		case int64:
			return x == float64(y)
		}
		return false
	default:
		return a == b
	}
}

var (
	reMu    sync.Mutex
	reCache = map[string]*regexp2.Regexp{}
)

// compileRE compiles a JavaScript RegExp with ECMAScript semantics.
func compileRE(r *jsrt.RegExp) (*regexp2.Regexp, error) {
	key := r.Flags + "/" + r.Source
	reMu.Lock()
	defer reMu.Unlock()
	if re, ok := reCache[key]; ok {
		return re, nil
	}
	opts := regexp2.ECMAScript
	for _, f := range r.Flags {
		switch f {
		case 'i':
			opts |= regexp2.IgnoreCase
		case 'm':
			opts |= regexp2.Multiline
		case 's':
			opts |= regexp2.Singleline
		case 'u', 'v':
			opts |= regexp2.Unicode
		}
	}
	re, err := regexp2.Compile(r.Source, opts)
	if err != nil {
		// Unicode mode and ECMAScript mode do not combine in regexp2;
		// fall back to ECMAScript alone.
		re, err = regexp2.Compile(r.Source, opts&^regexp2.Unicode)
		if err != nil {
			return nil, fmt.Errorf("the RegExp /%s/ cannot be matched: %v", r.Source, err)
		}
	}
	reCache[key] = re
	return re, nil
}
