package extensions

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
)

// Bundled skills: skills sxh ships, as Claude Code 2.1.337 ships its
// bundled skills (the Artifact and DesignSync companions). Each has an
// Enabled gate evaluated per session (Claude Code's isEnabled); the
// disableBundledSkills setting and CLAUDE_CODE_DISABLE_BUNDLED_SKILLS
// remove them all. A bundled skill with files is written to a folder
// of its own the first time it is offered, which is its base directory.

// BundledSkill is one skill sxh ships.
type BundledSkill struct {
	Skill
	// Files is the skill's folder (SKILL.md and its supporting files);
	// nil for a skill that is text only.
	Files fs.FS
	// Enabled reports whether a session is offered the skill (nil: on).
	Enabled func(ctx context.Context, sessionID string) bool
}

var (
	bundledMu sync.Mutex
	bundled   = map[string]BundledSkill{}
	extracted = map[string]string{}
)

// RegisterBundledSkill adds or replaces a bundled skill by name.
func RegisterBundledSkill(b BundledSkill) {
	b.Source, b.Scope = SourceBundled, ScopeBundled
	bundledMu.Lock()
	defer bundledMu.Unlock()
	bundled[b.Name] = b
}

// BundledSkills lists the registered bundled skills by name.
func BundledSkills() []BundledSkill {
	bundledMu.Lock()
	defer bundledMu.Unlock()
	out := make([]BundledSkill, 0, len(bundled))
	for _, b := range bundled {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// OfferedBundledSkills are the bundled skills a session is offered,
// their files written out.
func OfferedBundledSkills(ctx context.Context, sessionID string) []Skill {
	var out []Skill
	for _, b := range BundledSkills() {
		if b.Enabled != nil && !b.Enabled(ctx, sessionID) {
			continue
		}
		sk := b.Skill
		if b.Files != nil {
			dir, err := extractBundled(b)
			if err != nil {
				continue
			}
			sk.Dir, sk.Path = dir, filepath.Join(dir, "SKILL.md")
		}
		out = append(out, sk)
	}
	return out
}

// extractBundled writes a bundled skill's files under the temporary
// directory, in a folder named after their content, once per process.
func extractBundled(b BundledSkill) (string, error) {
	bundledMu.Lock()
	defer bundledMu.Unlock()
	if d, ok := extracted[b.Name]; ok {
		return d, nil
	}
	h := sha256.New()
	var paths []string
	_ = fs.WalkDir(b.Files, ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			paths = append(paths, p)
		}
		return nil
	})
	sort.Strings(paths)
	for _, p := range paths {
		data, err := fs.ReadFile(b.Files, p)
		if err != nil {
			return "", err
		}
		h.Write([]byte(p))
		h.Write(data)
	}
	dir := filepath.Join(os.TempDir(), "sxh-bundled-skills-"+strconv.Itoa(os.Getuid()), b.Name+"-"+hex.EncodeToString(h.Sum(nil))[:12])
	if _, err := os.Stat(filepath.Join(dir, "SKILL.md")); err != nil {
		tmp := dir + ".tmp" + strconv.Itoa(os.Getpid())
		_ = os.RemoveAll(tmp)
		for _, p := range paths {
			data, _ := fs.ReadFile(b.Files, p)
			dst := filepath.Join(tmp, filepath.FromSlash(p))
			if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
				return "", err
			}
			if err := os.WriteFile(dst, data, 0o600); err != nil {
				return "", err
			}
		}
		_ = os.MkdirAll(filepath.Dir(dir), 0o700)
		if err := os.Rename(tmp, dir); err != nil {
			_ = os.RemoveAll(tmp)
			if _, serr := os.Stat(filepath.Join(dir, "SKILL.md")); serr != nil {
				return "", err
			}
		}
	}
	extracted[b.Name] = dir
	return dir, nil
}
