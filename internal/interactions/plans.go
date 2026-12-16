package interactions

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/workspace/facts"
)

// MaxPlanBytes bounds a plan file.
const MaxPlanBytes = 1 << 20

// PlanStore keeps one daemon-owned plan file per session:
// <dir>/<name>.md, the name Claude Code's plan slug (NameFor). ExitPlanMode writes it, clients read and
// rewrite it through plan.get and plan.update (to edit it in $EDITOR), and
// the content at approval time is what the model is told to follow.
type PlanStore struct {
	dir string
	// DirFor, when set, returns the plan directory of a session ("" =
	// the store directory): the plansDirectory setting.
	DirFor func(sessionID string) string
	// NameFor, when set, returns the file name (without .md) of a
	// session's plan in dir (Claude Code's plan slug); "" or unset: the
	// session id.
	NameFor func(sessionID, dir string) string
}

// NewPlanStore returns a store rooted at dir (conventionally
// <data_dir>/plans). The directory is created on first write.
func NewPlanStore(dir string) *PlanStore { return &PlanStore{dir: dir} }

// Plan is the content of a plan file.
type Plan struct {
	SessionID string
	Path      string
	Content   string
	Exists    bool
	UpdatedAt time.Time
}

// Path returns the plan file path of a session. The session id is
// validated, so the path cannot leave the store directory.
func (p *PlanStore) Path(sessionID string) (string, error) {
	if p == nil || p.dir == "" {
		return "", fmt.Errorf("%w: plan files are not configured", ErrInvalid)
	}
	if err := domain.ValidID(domain.PrefixSession, sessionID); err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	dir := p.dirOf(sessionID)
	name := sessionID
	if p.NameFor != nil {
		if n := p.NameFor(sessionID, dir); n != "" && !strings.ContainsAny(n, `/\`) && n != "." && n != ".." {
			name = n
		}
	}
	return filepath.Join(dir, name+".md"), nil
}

func (p *PlanStore) dirOf(sessionID string) string {
	if p.DirFor != nil {
		if d := p.DirFor(sessionID); d != "" {
			return d
		}
	}
	return p.dir
}

// Read returns the session's plan. A session without a plan file yields
// Exists=false and empty content, not an error.
func (p *PlanStore) Read(sessionID string) (Plan, error) {
	path, err := p.Path(sessionID)
	if err != nil {
		return Plan{}, err
	}
	out := Plan{SessionID: sessionID, Path: path}
	fi, err := facts.Cached.Stat(path) // PERF-DMN-15
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return Plan{}, fmt.Errorf("interactions: plan file: %w", err)
	}
	if fi.Size() > MaxPlanBytes {
		return Plan{}, fmt.Errorf("%w: plan file is larger than %d bytes", ErrInvalid, MaxPlanBytes)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return Plan{}, fmt.Errorf("interactions: plan file: %w", err)
	}
	out.Content, out.Exists, out.UpdatedAt = string(raw), true, fi.ModTime().UTC()
	return out, nil
}

// Write replaces the session's plan atomically (temporary file + rename)
// and returns the stored plan.
func (p *PlanStore) Write(sessionID, content string) (Plan, error) {
	path, err := p.Path(sessionID)
	if err != nil {
		return Plan{}, err
	}
	if len(content) > MaxPlanBytes {
		return Plan{}, fmt.Errorf("%w: plan is larger than %d bytes", ErrInvalid, MaxPlanBytes)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Plan{}, fmt.Errorf("interactions: plan directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, "."+strings.TrimSuffix(filepath.Base(path), ".md")+".*.tmp")
	if err != nil {
		return Plan{}, fmt.Errorf("interactions: plan file: %w", err)
	}
	tmpName := tmp.Name()
	_, werr := tmp.WriteString(content)
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(tmpName, 0o600)
	}
	if werr == nil {
		werr = os.Rename(tmpName, path)
	}
	if werr != nil {
		_ = os.Remove(tmpName)
		return Plan{}, fmt.Errorf("interactions: write plan file: %w", werr)
	}
	return p.Read(sessionID)
}

// Remove deletes the session's plan file (a missing file is not an error).
func (p *PlanStore) Remove(sessionID string) error {
	path, err := p.Path(sessionID)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
