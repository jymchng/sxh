package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFollowPath(t *testing.T) {
	base := realPath(t, t.TempDir())
	w, out := filepath.Join(base, "w"), filepath.Join(base, "out")
	for _, d := range []string{w, filepath.Join(w, "sub"), filepath.Join(out, "dir")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{
		"dlink": filepath.Join(out, "dir"), "rel": "../out/dir", "dang": filepath.Join(out, "none"),
		"two": "dlink", "loop": "loop", "in": "sub",
	} {
		if err := os.Symlink(target, filepath.Join(w, link)); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		in, want string
		ok       bool
	}{
		{"sub/x", w + "/sub/x", true},
		{"dlink", out + "/dir", true},
		{"dlink/new/deep", out + "/dir/new/deep", true},
		{"rel/f", out + "/dir/f", true},
		{"two/f", out + "/dir/f", true},
		{"dang", out + "/none", true},
		{"dlink/../zz", out + "/zz", true},
		{"none/../zz", w + "/zz", true},
		{"in/x", w + "/sub/x", true},
		{"./sub//x/", w + "/sub/x", true},
		{"loop", w + "/loop", false},
	} {
		if got, ok := FollowPath(w + "/" + c.in); got != c.want || ok != c.ok {
			t.Errorf("FollowPath(%s) = %s, %v; want %s, %v", c.in, got, ok, c.want, c.ok)
		}
	}
	// A dangling link lands on its target, not in the folder it is in.
	if got := RealPath(w + "/dang"); got != out+"/none" {
		t.Errorf("RealPath(dang) = %s", got)
	}
}
