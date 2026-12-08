package application

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// Session name uniqueness, as Claude Code 2.1.337's /rename (t7o, B, O;
// tengu_session_name_uniqueness on): when another live session holds the
// name the user asks for, this session takes "<name>-<adjective>-<noun>"
// instead, a suffix no live session holds. A live session is one that is
// not archived or deleted and has a connected client (Claude Code: a
// running process on this machine).

// sessionNameMax is Claude Code's name length cap (wB).
const sessionNameMax = 200

// sessionNameTries is how many random suffixes are drawn before a number
// is added (Claude Code's Y).
const sessionNameTries = 16

var nameSpace = regexp.MustCompile(`\s+`)

// SessionNameKey is Claude Code's name comparison key (ci): control and
// format characters dropped, trimmed, lower case, whitespace runs as "-".
func SessionNameKey(name string) string {
	s := strings.Map(func(r rune) rune {
		if (unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Cs, r)) && !unicode.IsSpace(r) {
			return -1
		}
		return r
	}, name)
	return nameSpace.ReplaceAllString(strings.ToLower(strings.TrimSpace(s)), "-")
}

// SessionRenameUnique renames a session to name unless another live
// session holds it, in which case it takes a suffixed name; connected
// reports a client with a live connection (nil: every attachment).
func (s *Services) SessionRenameUnique(ctx context.Context, id, name string, connected func(clientID string) bool) (*session.Session, error) {
	final, err := s.uniqueSessionName(ctx, id, name, connected)
	if err != nil {
		return nil, err
	}
	return s.SessionUpdate(ctx, id, final, nil)
}

func (s *Services) uniqueSessionName(ctx context.Context, id, name string, connected func(string) bool) (string, error) {
	key := SessionNameKey(name)
	if key == "" {
		return name, nil
	}
	attached, err := sqlite.AgentRepo{}.AttachedClientsTx(ctx, s.db.SQL())
	if err != nil {
		return "", err
	}
	list, err := s.SessionList(ctx, nil, 0)
	if err != nil {
		return "", err
	}
	taken := map[string]bool{}
	held := false
	for _, o := range list {
		if o.ID == id || o.Status.Terminal() || o.Name == "" {
			continue
		}
		live := false
		for _, c := range attached[o.ID] {
			if connected == nil || connected(c) {
				live = true
				break
			}
		}
		if !live {
			continue
		}
		k := SessionNameKey(o.Name)
		taken[k] = true
		if k == key {
			held = true
		}
	}
	if !held {
		return name, nil
	}
	with := func(suffix string) string {
		base := []rune(name)
		if n := sessionNameMax - len([]rune(suffix)) - 1; len(base) > n {
			base = base[:n]
		}
		return string(base) + "-" + suffix
	}
	for i := 0; i < sessionNameTries; i++ {
		if c := with(pick(planAdjectives) + "-" + pick(planNouns)); !taken[SessionNameKey(c)] {
			return c, nil
		}
	}
	for i := 2; ; i++ {
		if c := with(pick(planAdjectives) + "-" + pick(planNouns) + "-" + strconv.Itoa(i)); !taken[SessionNameKey(c)] {
			return c, nil
		}
	}
}
