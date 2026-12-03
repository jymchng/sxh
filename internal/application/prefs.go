package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// Per-principal client preferences (HUB-18): one JSON object per
// (principal, key), shared by every client of the principal, so pins,
// order, collapsed groups and seen markers agree across clients and
// restarts. The daemon does not interpret the value; docs/protocol.md
// documents the shape of key "hub".

// MaxPrefsBytes bounds one preference document.
const MaxPrefsBytes = 256 << 10

var prefsKeyRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,63}$`)

// Prefs is a stored preference document (Revision 0 and Value null when
// none was written).
type Prefs struct {
	Key       string          `json:"key"`
	Principal string          `json:"principal"`
	Value     json.RawMessage `json:"value"`
	Revision  int64           `json:"revision"`
	UpdatedAt *time.Time      `json:"updated_at,omitempty"`
	UpdatedBy string          `json:"updated_by,omitempty"`
	Unchanged bool            `json:"unchanged,omitempty"`
}

func prefsOf(principal, key string, p *sqlite.ClientPref) *Prefs {
	out := &Prefs{Key: key, Principal: principal, Value: json.RawMessage("null")}
	if p != nil {
		at := p.UpdatedAt.UTC()
		out.Value, out.Revision, out.UpdatedAt, out.UpdatedBy = json.RawMessage(p.Value), p.Revision, &at, p.UpdatedBy
	}
	return out
}

func checkPrefsKey(key string) error {
	if !prefsKeyRE.MatchString(key) {
		return fmt.Errorf("%w: key %q: use 1-64 of a-z 0-9 _ . - (starting with a letter or digit)", errInvalid, key)
	}
	return nil
}

// PrefsGet reads a principal's preference document.
func (s *Services) PrefsGet(ctx context.Context, principal, key string) (*Prefs, error) {
	if err := checkPrefsKey(key); err != nil {
		return nil, err
	}
	p, err := s.repos.Prefs.GetTx(ctx, s.db.SQL(), principal, key)
	if errors.Is(err, sqlite.ErrNotFound) {
		return prefsOf(principal, key, nil), nil
	}
	if err != nil {
		return nil, err
	}
	return prefsOf(principal, key, p), nil
}

// PrefsSet replaces a principal's preference document. expected < 0
// writes unconditionally; otherwise the stored revision (0 when none)
// must match, else -32002 {reason: revision_mismatch, revision}. A value
// equal to the stored one is not written again (unchanged: true).
func (s *Services) PrefsSet(ctx context.Context, principal, key string, value json.RawMessage, expected int64, clientID string) (*Prefs, error) {
	if err := checkPrefsKey(key); err != nil {
		return nil, err
	}
	var obj map[string]any
	if err := json.Unmarshal(value, &obj); err != nil || obj == nil {
		return nil, fmt.Errorf("%w: value must be a JSON object", errInvalid)
	}
	compact := &bytes.Buffer{}
	if err := json.Compact(compact, value); err != nil {
		return nil, fmt.Errorf("%w: value: %v", errInvalid, err)
	}
	if compact.Len() > MaxPrefsBytes {
		return nil, fmt.Errorf("%w: value is %d bytes, more than %d", errInvalid, compact.Len(), MaxPrefsBytes)
	}
	var out *Prefs
	err := s.db.WithTx(ctx, func(tx *sqlTx) error {
		cur, err := s.repos.Prefs.GetTx(ctx, tx, principal, key)
		if err != nil && !errors.Is(err, sqlite.ErrNotFound) {
			return err
		}
		if cur != nil && cur.Value == compact.String() && (expected < 0 || expected == cur.Revision) {
			out = prefsOf(principal, key, cur)
			out.Unchanged = true
			return nil
		}
		p, err := s.repos.Prefs.SetTx(ctx, tx, &sqlite.ClientPref{Principal: principal, Key: key, Value: compact.String(), UpdatedBy: clientID}, expected)
		if errors.Is(err, sqlite.ErrRevisionMismatch) {
			rev := int64(0)
			if p != nil {
				rev = p.Revision
			}
			return NewCodedError(-32002, "conflict", map[string]any{
				"reason": "revision_mismatch", "revision": rev,
				"detail": fmt.Sprintf("prefs %s is at revision %d, not %d", key, rev, expected)})
		}
		if err != nil {
			return err
		}
		out = prefsOf(principal, key, p)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
