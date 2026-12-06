package builtin

import (
	"encoding/json"
	"strings"
	"testing"
)

// TOOL-78: the extended variant advertises Claude Code's extended schema
// and text; the html variant its HTML preview text.
func TestAskUserQuestionVariants(t *testing.T) {
	for _, o := range []AskOptions{{}, {Extended: true}, {PreviewFormat: "html"}, {Extended: true, PreviewFormat: "html"}} {
		d := NewAskUserQuestionWith(nil, o).Definition()
		var v map[string]any
		if err := json.Unmarshal(d.InputSchema, &v); err != nil {
			t.Fatalf("%+v: schema: %v", o, err)
		}
		_, hasTitle := v["properties"].(map[string]any)["title"]
		if hasTitle != o.Extended {
			t.Fatalf("%+v: title in schema = %v", o, hasTitle)
		}
		if strings.Contains(d.Description, "Extended questions (this host renders them):") != o.Extended {
			t.Fatalf("%+v: extended text", o)
		}
		html := strings.Contains(d.Description, "Preview content must be a self-contained HTML fragment (no <html>/<body> wrapper, no <script> or <style> tags — use inline style attributes instead).")
		if html != (o.PreviewFormat == "html") {
			t.Fatalf("%+v: html text %v", o, html)
		}
	}
}
