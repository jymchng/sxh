package sandbox

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// D348-36: a guard place where a link or a file appeared is renamed,
// not deleted; an empty directory is removed, a full one stays.
func TestRemoveGuardsRenamesLinksAndFiles(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real-hooks")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "hooks")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(file, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(dir, "empty")
	full := filepath.Join(dir, "full")
	_ = os.Mkdir(empty, 0o755)
	_ = os.MkdirAll(filepath.Join(full, "x"), 0o755)

	renamed := RemoveGuards([]string{link, file, empty, full, filepath.Join(dir, "missing")})
	if len(renamed) != 2 {
		t.Fatalf("renamed %v", renamed)
	}
	re := regexp.MustCompile(`^\.(hooks|settings\.json)\.sxh-sandbox-quarantine-[0-9a-f]{12}$`)
	for _, r := range renamed {
		if !re.MatchString(filepath.Base(r)) || filepath.Dir(r) != dir {
			t.Errorf("new name %q", r)
		}
	}
	if fi, err := os.Lstat(renamed[0]); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link is gone: %v", err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Errorf("the link's target is gone: %v", err)
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Errorf("the link still has its name: %v", err)
	}
	if _, err := os.Stat(empty); !os.IsNotExist(err) {
		t.Errorf("the empty mount point stays: %v", err)
	}
	if _, err := os.Stat(full); err != nil {
		t.Errorf("a full folder was removed: %v", err)
	}
	note := QuarantineNote(renamed)
	if !strings.HasPrefix(note, "sxh renamed one or more entries in a .git folder, or links to settings or other protected files, so that nothing outside the sandbox follows them. Each now has a name like .<name>.sxh-sandbox-quarantine-<id>: ") ||
		!strings.Contains(note, renamed[1]) {
		t.Errorf("note %q", note)
	}
	if QuarantineNote(nil) != "" {
		t.Error("a note with nothing renamed")
	}
}
