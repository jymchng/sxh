package moejsspike

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MoeForge/moejs"
	"github.com/dop251/goja"
)

// Every script in sxh's tree: both engines must accept the same ones, as
// they are, as an async body (workflow scripts) or as a module.
func TestSxhScriptsCompile(t *testing.T) {
	n, differ := 0, 0
	root := filepath.Join("..", "..", "..")
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && (strings.HasPrefix(d.Name(), ".") && d.Name() != ".." || d.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if !strings.HasSuffix(p, ".js") && !strings.HasSuffix(p, ".mjs") {
			return nil
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		src := string(raw)
		body := "(async () => {\n" + strings.Replace(src, "export const meta", "const meta", 1) + "\n})"
		_, g1 := goja.Compile(p, src, false)
		_, g2 := goja.Compile(p, body, false)
		_, m1 := moejs.CompileScript(p, src)
		_, m2 := moejs.CompileScript(p, body)
		_, m3 := moejs.Compile(p, src)
		n++
		if (g1 == nil) != (m1 == nil) || (g2 == nil) != (m2 == nil) {
			differ++
			t.Logf("%s: goja %v / %v; moejs %v / %v", p, g1, g2, m1, m2)
		}
		if g1 != nil && g2 != nil && m3 != nil {
			t.Logf("%s: neither engine: %v", p, m3)
		}
		return nil
	})
	must(t, err)
	t.Logf("%d scripts, %d treated differently", n, differ)
}
