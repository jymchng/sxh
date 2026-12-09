package plugins

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Semantic versions and node-semver ranges, as Claude Code applies them
// to plugin dependencies (docs: plugins/dependencies, "a semantic-version
// range such as ~2.1.0, ^2.0, >=1.4, =2.1.0", node-semver's grammar).
// A range does not match a pre-release version unless one of its
// comparators names a pre-release of the same major.minor.patch.

// Version is a parsed semantic version.
type Version struct {
	Major, Minor, Patch int
	Pre                 []string
}

// ParseVersion parses "1.2.3", "v1.2.3", "1.2.3-beta.1" (build metadata
// "+..." is ignored).
func ParseVersion(s string) (Version, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "=")
	if i := strings.IndexByte(s, '+'); i >= 0 {
		s = s[:i]
	}
	var v Version
	core := s
	if i := strings.IndexByte(s, '-'); i >= 0 {
		core = s[:i]
		if s[i+1:] == "" {
			return v, fmt.Errorf("invalid version %q", s)
		}
		v.Pre = strings.Split(s[i+1:], ".")
	}
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return v, fmt.Errorf("invalid version %q", s)
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || p == "" {
			return v, fmt.Errorf("invalid version %q", s)
		}
		switch i {
		case 0:
			v.Major = n
		case 1:
			v.Minor = n
		default:
			v.Patch = n
		}
	}
	return v, nil
}

func (v Version) String() string {
	s := fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
	if len(v.Pre) > 0 {
		s += "-" + strings.Join(v.Pre, ".")
	}
	return s
}

// Compare orders two versions (-1, 0, 1) by semver precedence.
func (v Version) Compare(o Version) int {
	for _, d := range [][2]int{{v.Major, o.Major}, {v.Minor, o.Minor}, {v.Patch, o.Patch}} {
		if d[0] != d[1] {
			if d[0] < d[1] {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(v.Pre) == 0 && len(o.Pre) == 0:
		return 0
	case len(v.Pre) == 0:
		return 1
	case len(o.Pre) == 0:
		return -1
	}
	for i := 0; i < len(v.Pre) && i < len(o.Pre); i++ {
		a, b := v.Pre[i], o.Pre[i]
		an, aerr := strconv.Atoi(a)
		bn, berr := strconv.Atoi(b)
		switch {
		case aerr == nil && berr == nil:
			if an != bn {
				if an < bn {
					return -1
				}
				return 1
			}
		case aerr == nil:
			return -1
		case berr == nil:
			return 1
		case a != b:
			if a < b {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(v.Pre) < len(o.Pre):
		return -1
	case len(v.Pre) > len(o.Pre):
		return 1
	}
	return 0
}

// comparator is one "<op><version>" test.
type comparator struct {
	op string // "<", "<=", ">", ">=", "="
	v  Version
}

func (c comparator) test(v Version) bool {
	n := v.Compare(c.v)
	switch c.op {
	case "<":
		return n < 0
	case "<=":
		return n <= 0
	case ">":
		return n > 0
	case ">=":
		return n >= 0
	}
	return n == 0
}

// Range is a parsed node-semver range: alternatives ("||") of comparator
// sets (all must hold).
type Range struct {
	raw  string
	sets [][]comparator
}

// String is the range as written.
func (r Range) String() string { return r.raw }

// Match reports whether v satisfies the range.
func (r Range) Match(v Version) bool {
	for _, set := range r.sets {
		if matchSet(set, v) {
			return true
		}
	}
	return false
}

func matchSet(set []comparator, v Version) bool {
	for _, c := range set {
		if !c.test(v) {
			return false
		}
	}
	if len(v.Pre) == 0 {
		return true
	}
	// A pre-release matches only when a comparator of the set names a
	// pre-release of the same major.minor.patch (opt-in, as ^2.0.0-0).
	for _, c := range set {
		if len(c.v.Pre) > 0 && c.v.Major == v.Major && c.v.Minor == v.Minor && c.v.Patch == v.Patch {
			return true
		}
	}
	return false
}

// errRange is the error of an unreadable range.
var errRange = errors.New("invalid version range")

// ParseRange parses a node-semver range: "", "*", "x", "1.2.3",
// "=1.2.3", ">=1.4", "<2", "~2.1.0", "^2.0", "1.x", "1.2.3 - 2.0.0",
// comparators joined by spaces (and) and "||" (or).
func ParseRange(s string) (Range, error) {
	r := Range{raw: strings.TrimSpace(s)}
	for _, alt := range strings.Split(s, "||") {
		set, err := parseSet(strings.TrimSpace(alt))
		if err != nil {
			return Range{}, fmt.Errorf("%w %q", errRange, s)
		}
		r.sets = append(r.sets, set)
	}
	return r, nil
}

func parseSet(s string) ([]comparator, error) {
	if s == "" || s == "*" || s == "x" || s == "X" {
		return []comparator{{">=", Version{}}}, nil
	}
	fields := strings.Fields(s)
	// Hyphen range "a - b".
	if len(fields) == 3 && fields[1] == "-" {
		lo, _, err := partial(fields[0])
		if err != nil {
			return nil, err
		}
		hi, n, err := partial(fields[2])
		if err != nil {
			return nil, err
		}
		out := []comparator{{">=", lo}}
		switch n {
		case 3:
			out = append(out, comparator{"<=", hi})
		case 2:
			out = append(out, comparator{"<", Version{Major: hi.Major, Minor: hi.Minor + 1}})
		case 1:
			out = append(out, comparator{"<", Version{Major: hi.Major + 1}})
		}
		return out, nil
	}
	// Operators separated from their version by spaces ("> = 1") are
	// joined back.
	var toks []string
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if strings.Trim(f, "<>=~^") == "" && i+1 < len(fields) {
			f += fields[i+1]
			i++
		}
		toks = append(toks, f)
	}
	var out []comparator
	for _, t := range toks {
		cs, err := parseComparator(t)
		if err != nil {
			return nil, err
		}
		out = append(out, cs...)
	}
	return out, nil
}

// partial parses a version with x-ranges ("1", "1.2", "1.x", "1.2.*");
// n is how many numbers were given.
func partial(s string) (Version, int, error) {
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "=")
	var v Version
	if i := strings.IndexByte(s, '+'); i >= 0 {
		s = s[:i]
	}
	core := s
	if i := strings.IndexByte(s, '-'); i >= 0 {
		core = s[:i]
		v.Pre = strings.Split(s[i+1:], ".")
	}
	parts := strings.Split(core, ".")
	if len(parts) > 3 || core == "" {
		return v, 0, errRange
	}
	n := 0
	for i, p := range parts {
		if p == "x" || p == "X" || p == "*" {
			break
		}
		x, err := strconv.Atoi(p)
		if err != nil || x < 0 {
			return v, 0, errRange
		}
		switch i {
		case 0:
			v.Major = x
		case 1:
			v.Minor = x
		default:
			v.Patch = x
		}
		n++
	}
	if n < 3 {
		v.Pre = nil
	}
	return v, n, nil
}

func parseComparator(t string) ([]comparator, error) {
	op := ""
	for _, p := range []string{">=", "<=", ">", "<", "=", "~>", "~", "^"} {
		if strings.HasPrefix(t, p) {
			op, t = p, t[len(p):]
			break
		}
	}
	v, n, err := partial(t)
	if err != nil {
		return nil, err
	}
	if t == "*" || t == "x" || t == "X" {
		n = 0
	}
	upper := func(n int) Version {
		switch n {
		case 0:
			return Version{Major: 1 << 30}
		case 1:
			return Version{Major: v.Major + 1}
		}
		return Version{Major: v.Major, Minor: v.Minor + 1}
	}
	switch op {
	case "", "=":
		if n == 3 {
			return []comparator{{"=", v}}, nil
		}
		if n == 0 {
			return []comparator{{">=", Version{}}}, nil
		}
		return []comparator{{">=", v}, {"<", upper(n)}}, nil
	case "~", "~>":
		if n == 0 {
			return []comparator{{">=", Version{}}}, nil
		}
		if n == 1 {
			return []comparator{{">=", v}, {"<", upper(1)}}, nil
		}
		return []comparator{{">=", v}, {"<", upper(2)}}, nil
	case "^":
		if n == 0 {
			return []comparator{{">=", Version{}}}, nil
		}
		var hi Version
		switch {
		case v.Major > 0 || n == 1:
			hi = Version{Major: v.Major + 1}
		case v.Minor > 0 || n == 2:
			hi = Version{Major: 0, Minor: v.Minor + 1}
		default:
			hi = Version{Patch: v.Patch + 1}
		}
		return []comparator{{">=", v}, {"<", hi}}, nil
	case ">":
		if n == 3 {
			return []comparator{{">", v}}, nil
		}
		if n == 0 {
			return []comparator{{"<", Version{}}}, nil
		}
		return []comparator{{">=", upper(n)}}, nil
	case ">=":
		return []comparator{{">=", v}}, nil
	case "<":
		return []comparator{{"<", v}}, nil
	case "<=":
		if n == 3 {
			return []comparator{{"<=", v}}, nil
		}
		if n == 0 {
			return []comparator{{">=", Version{}}}, nil
		}
		return []comparator{{"<", upper(n)}}, nil
	}
	return nil, errRange
}

// Highest returns the highest of versions that satisfies every range,
// and false when none does.
func Highest(versions []Version, ranges ...Range) (Version, bool) {
	var best Version
	found := false
	for _, v := range versions {
		ok := true
		for _, r := range ranges {
			if !r.Match(v) {
				ok = false
				break
			}
		}
		if ok && (!found || v.Compare(best) > 0) {
			best, found = v, true
		}
	}
	return best, found
}
