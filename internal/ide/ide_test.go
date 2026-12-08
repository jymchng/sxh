package ide

import "testing"

func TestWithServer(t *testing.T) {
	doc, err := WithServer(`{"mcpServers":{"a":{"command":"x"}}}`, map[string]any{"type": "ws", "url": "ws://127.0.0.1:1"})
	if err != nil || ServerURL(doc) != "ws://127.0.0.1:1" {
		t.Fatalf("%s %v", doc, err)
	}
	doc, _ = WithServer(doc, nil)
	if doc != `{"mcpServers":{"a":{"command":"x"}}}` {
		t.Fatal(doc)
	}
	if doc, _ = WithServer(`{"mcpServers":{"ide":{}}}`, nil); doc != "" {
		t.Fatal(doc)
	}
}

func TestKindAndFolders(t *testing.T) {
	for name, want := range map[string]string{"Visual Studio Code": "code", "VSCodium": "codium", "Cursor": "cursor", "Windsurf": "windsurf", "VS Code Insiders": "", "IntelliJ IDEA": ""} {
		if got := OpenCommand(name); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := FormatFolders([]string{"/w/a", "/x/b", "/y"}, "/w", 100); got != "a, /x/b, …" {
		t.Fatal(got)
	}
	if got := FormatFolders([]string{"/very/long/path/name"}, "/w", 10); got != "…path/name" {
		t.Fatal(got)
	}
}
