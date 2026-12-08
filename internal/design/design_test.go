package design

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

func newTool(t *testing.T) (*Tool, string) {
	t.Helper()
	root := t.TempDir()
	cwd := filepath.Join(root, "ws")
	_ = os.MkdirAll(cwd, 0o755)
	return &Tool{Store: &Store{Dir: filepath.Join(root, "design")}, Cwd: cwd, Plans: NewPlans(),
		Allowed: func(p string) bool { return inside(cwd, p) }}, cwd
}

func call(t *testing.T, tl *Tool, in map[string]any) (map[string]any, tools.Result) {
	t.Helper()
	raw, _ := json.Marshal(in)
	res, err := tl.Execute(context.Background(), raw)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if !res.IsError {
		if err := json.Unmarshal([]byte(res.Output), &out); err != nil {
			t.Fatalf("output not JSON: %s", res.Output)
		}
	}
	return out, res
}

// DSYNC-01: Claude Code's definition, without claude.ai.
func TestDefinition(t *testing.T) {
	d := (&Tool{}).Definition()
	if d.Name != "DesignSync" || strings.Contains(d.Description, "claude.ai") || !strings.Contains(d.Description, "local design store") {
		t.Fatalf("%.400s", d.Description)
	}
	if !strings.Contains(string(d.InputSchema), `"report_validate"`) {
		t.Fatal("schema")
	}
	tl := &Tool{}
	if tl.CallEffects(json.RawMessage(`{"method":"finalize_plan"}`))[0] != tools.EffectWrite || tl.CallEffects(json.RawMessage(`{"method":"write_files"}`))[0] != tools.EffectRead {
		t.Fatal("effects")
	}
}

// DSYNC-02..05: create, plan, write from disk, list, read, delete,
// assets; the plan's bounds and reserved paths.
func TestRoundTrip(t *testing.T) {
	tl, cwd := newTool(t)
	bundle := filepath.Join(cwd, "bundle")
	for p, c := range map[string]string{"components/button/index.html": "<button>x</button>", "tokens.css": ":root{}", "logo.png": "\x89PNG", "CLAUDE.md": "x"} {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(bundle, p)), 0o755)
		_ = os.WriteFile(filepath.Join(bundle, p), []byte(c), 0o644)
	}
	if _, r := call(t, tl, map[string]any{"method": "get_file", "projectId": "x"}); !r.IsError || r.Output != "get_file requires: path." {
		t.Fatalf("requires: %s", r.Output)
	}
	cp, _ := call(t, tl, map[string]any{"method": "create_project", "name": "Acme UI"})
	pid := cp["projectId"].(string)
	lp, _ := call(t, tl, map[string]any{"method": "list_projects"})
	if len(lp["projects"].([]any)) != 1 {
		t.Fatal(lp)
	}
	gp, _ := call(t, tl, map[string]any{"method": "get_project", "projectId": pid})
	if gp["type"] != ProjectType || !strings.HasSuffix(gp["dir"].(string), "/files") {
		t.Fatal(gp)
	}
	if _, r := call(t, tl, map[string]any{"method": "write_files", "projectId": pid, "planId": "plan_x_000000000000", "files": []any{map[string]any{"path": "a", "localPath": "a"}}}); !strings.Contains(r.Output, "Plan token is missing") {
		t.Fatal(r.Output)
	}
	fp, _ := call(t, tl, map[string]any{"method": "finalize_plan", "projectId": pid, "localDir": "bundle", "writes": []string{"components/**/*.html", "tokens.css", "logo.png", "CLAUDE.md"}, "deletes": []string{"tokens.css"}})
	plan := fp["planId"].(string)
	if _, r := call(t, tl, map[string]any{"method": "write_files", "projectId": pid, "planId": plan, "files": []any{map[string]any{"path": "CLAUDE.md", "localPath": "CLAUDE.md"}}}); !strings.Contains(r.Output, "Cannot write reserved paths: CLAUDE.md") {
		t.Fatal(r.Output)
	}
	if _, r := call(t, tl, map[string]any{"method": "write_files", "projectId": pid, "planId": plan, "files": []any{map[string]any{"path": "other.css", "localPath": "tokens.css"}}}); !strings.Contains(r.Output, "outside the finalized plan: other.css") {
		t.Fatal(r.Output)
	}
	if _, r := call(t, tl, map[string]any{"method": "write_files", "projectId": pid, "planId": plan, "files": []any{map[string]any{"path": "tokens.css", "localPath": "../../etc/passwd"}}}); !r.IsError {
		t.Fatal("read outside localDir")
	}
	if _, r := call(t, tl, map[string]any{"method": "write_files", "projectId": pid, "planId": plan, "files": []any{map[string]any{"path": "tokens.css", "data": "x"}}}); !strings.Contains(r.Output, "inline data for tokens.css is not accepted") {
		t.Fatal(r.Output)
	}
	w, r := call(t, tl, map[string]any{"method": "write_files", "projectId": pid, "planId": plan, "files": []any{
		map[string]any{"path": "components/button/index.html", "localPath": "components/button/index.html"},
		map[string]any{"path": "tokens.css", "localPath": "tokens.css"},
		map[string]any{"path": "logo.png", "localPath": "logo.png"},
	}})
	if r.IsError || w["written"].(float64) != 3 {
		t.Fatal(r.Output)
	}
	lf, _ := call(t, tl, map[string]any{"method": "list_files", "projectId": pid})
	if got := lf["paths"].([]any); len(got) != 3 || got[0] != "components/button/index.html" {
		t.Fatal(lf)
	}
	gf, _ := call(t, tl, map[string]any{"method": "get_file", "projectId": pid, "path": "logo.png"})
	if gf["isBase64"] != true {
		t.Fatal(gf)
	}
	gf, _ = call(t, tl, map[string]any{"method": "get_file", "projectId": pid, "path": "tokens.css"})
	if gf["content"] != ":root{}" || gf["isBase64"] != false {
		t.Fatal(gf)
	}
	if ra, r := call(t, tl, map[string]any{"method": "register_assets", "projectId": pid, "planId": plan, "assets": []any{map[string]any{"name": "Buttons", "path": "components/button/index.html", "group": "Components"}}}); r.IsError || ra["registered"].(float64) != 1 {
		t.Fatal(r.Output)
	}
	if _, r := call(t, tl, map[string]any{"method": "delete_files", "projectId": pid, "planId": plan, "paths": []string{"logo.png"}}); !strings.Contains(r.Output, "Cannot delete paths outside the finalized plan: logo.png") {
		t.Fatal(r.Output)
	}
	if d, r := call(t, tl, map[string]any{"method": "delete_files", "projectId": pid, "planId": plan, "paths": []string{"tokens.css"}}); r.IsError || d["deleted"].(float64) != 1 {
		t.Fatal(r.Output)
	}
}

func TestNames(t *testing.T) {
	if got := StoredName("a/b#c’d….html"); got != "a/bc'd....html" {
		t.Fatal(got)
	}
	if StoredName("x/#?") != "" {
		t.Fatal("empty name")
	}
	if !InPlan("ui_kits/acme/x/y.html", []string{"ui_kits/acme/**/*.html"}) || InPlan("ui_kits/b/y.html", []string{"ui_kits/acme/**/*.html"}) || !InPlan("a/b.css", []string{"a/?.css"}) {
		t.Fatal("glob")
	}
	if _, err := GlobRE("*/*/*/*"); err == nil {
		t.Fatal("wildcard limit")
	}
	if !Reserved(".claude/settings.json") || !Reserved("Claude.MD") || Reserved("docs/claude.md") {
		t.Fatal("reserved")
	}
	tl, _ := newTool(t)
	if _, r := call(t, tl, map[string]any{"method": "finalize_plan", "projectId": "p", "writes": []string{"a/#"}, "deletes": []string{}}); !strings.Contains(r.Output, "leaves no usable name") {
		t.Fatal(r.Output)
	}
	if _, r := call(t, tl, map[string]any{"method": "finalize_plan", "projectId": "p", "writes": []string{"a/x#.css", "a/x.css"}, "deletes": []string{}}); !strings.Contains(r.Output, "under one name") {
		t.Fatal(r.Output)
	}
}
