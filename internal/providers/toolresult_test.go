package providers

import "testing"

func TestToolResultModelText(t *testing.T) {
	img := []ResultPart{{Type: "image", MediaType: "image/png", Data: "AAAA"}}
	for _, tc := range []struct {
		name string
		b    ToolResultBlock
		tool string
		want string
	}{
		{"text is kept", ToolResultBlock{Content: "out"}, "Bash", "out"},
		{"error text is kept", ToolResultBlock{Content: "Exit code 143", IsError: true}, "Bash", "Exit code 143"},
		{"empty error", ToolResultBlock{IsError: true}, "Bash", "Command failed with no output"},
		{"blank error", ToolResultBlock{Content: " \n\t", IsError: true}, "mcp__x__y", "Command failed with no output"},
		{"empty success", ToolResultBlock{}, "Bash", "(Bash completed with no output)"},
		{"blank success", ToolResultBlock{Content: "  \n"}, "execute_shell", "(execute_shell completed with no output)"},
		{"empty success, unknown tool", ToolResultBlock{}, "", "(Tool completed with no output)"},
		{"media without text", ToolResultBlock{Parts: img}, "read_file", ""},
		{"media error without text", ToolResultBlock{Parts: img, IsError: true}, "read_file", ""},
		{"blank text parts only", ToolResultBlock{IsError: true, Parts: []ResultPart{{Type: "text", Text: " "}}}, "x", "Command failed with no output"},
	} {
		if got := tc.b.ModelText(tc.tool); got != tc.want {
			t.Errorf("%s: ModelText = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestToolNames(t *testing.T) {
	names := ToolNames([]Message{
		{Role: RoleUser, Blocks: []ContentBlock{TextBlock{Text: "hi"}}},
		{Role: RoleAssistant, Blocks: []ContentBlock{TextBlock{Text: "ok"}, ToolUseBlock{CallID: "c1", Name: "execute_shell"}, ToolUseBlock{CallID: "c2", Name: "read_file"}}},
		{Role: RoleTool, Blocks: []ContentBlock{ToolResultBlock{CallID: "c1"}}},
	})
	if len(names) != 2 || names["c1"] != "execute_shell" || names["c2"] != "read_file" {
		t.Fatalf("names = %v", names)
	}
}
