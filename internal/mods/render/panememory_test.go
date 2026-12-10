package render

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

type nopEmit struct{}

func (nopEmit) Durable(context.Context, string, string, map[string]any) error { return nil }
func (nopEmit) Ephemeral(context.Context, string, string, map[string]any)     {}

func isPlaced(t *testing.T, v any) bool {
	t.Helper()
	b, _ := jsrt.Field(v, "isPlaced")
	return b == true
}

// TestPaneAskedAcrossSessions: an id the person opened is seated from
// 110 columns in a later session too, until they close it by hand; the
// record is pluginPanes.asked in the global state file, other keys kept.
func TestPaneAskedAcrossSessions(t *testing.T) {
	home := sxhhome.At(t.TempDir())
	if err := os.WriteFile(home.GlobalFile(), []byte(`{"numStartups":3,"pluginPanes":{"other":1}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	newSession := func() *Session {
		s := NewSession("s", nopEmit{}, nil, nil)
		s.Memory = GlobalPaneMemory{Home: home}
		s.columns = 120
		return s
	}
	s1 := newSession()
	v, err := s1.Open(ctx, "clock", PaneArgs{ModPane: modPane("tick")}, false, "")
	if err != nil || isPlaced(t, v) {
		t.Fatalf("unasked at 120 columns: %v %v", v, err)
	}
	if _, err := s1.Open(ctx, "clock", PaneArgs{ModPane: modPane("tick")}, true, ""); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(home.GlobalFile())
	var g map[string]any
	_ = json.Unmarshal(b, &g)
	pp, _ := g["pluginPanes"].(map[string]any)
	if g["numStartups"] != float64(3) || pp["other"] != float64(1) || len(pp["asked"].(map[string]any)["clock"].([]any)) != 1 {
		t.Fatalf("global file = %s", b)
	}

	s2 := newSession()
	if v, _ := s2.Open(ctx, "clock", PaneArgs{ModPane: modPane("tick")}, false, ""); !isPlaced(t, v) {
		t.Fatalf("an id asked before waits: %v", v)
	}
	if v, _ := s2.Open(ctx, "clock", PaneArgs{ModPane: modPane("other")}, false, ""); isPlaced(t, v) {
		t.Fatalf("another id of the plugin is seated: %v", v)
	}
	if err := s2.ClosePane("tick", "", "person", nil); err != nil {
		t.Fatal(err)
	}
	s3 := newSession()
	if v, _ := s3.Open(ctx, "clock", PaneArgs{ModPane: modPane("tick")}, false, ""); isPlaced(t, v) {
		t.Fatalf("closed by hand, still seated at 120: %v", v)
	}
	if (GlobalPaneMemory{Home: home}).Asked("clock", "tick") {
		t.Fatal("record kept after the person's close")
	}
}

func modPane(id string) dto.ModPane { return dto.ModPane{ID: id} }
