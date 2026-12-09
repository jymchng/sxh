package frontyaml

import "testing"

func TestBlockHooks(t *testing.T) {
	doc := "---\nname: check\ndescription: x\nhooks:\n  PreToolUse:\n    - matcher: \"Bash\"\n      hooks:\n        - type: command\n          command: \"./scripts/check.sh\"\n          once: true\n          timeout: 5\n  Stop:\n  - hooks: [{\"type\": \"prompt\", \"prompt\": \"done?\"}]\nmodel: haiku\n---\nbody\n"
	got, err := Block(doc, "hooks")
	if err != nil {
		t.Fatal(err)
	}
	want := `{"PreToolUse":[{"hooks":[{"command":"./scripts/check.sh","once":true,"timeout":5,"type":"command"}],"matcher":"Bash"}],"Stop":[{"hooks":[{"prompt":"done?","type":"prompt"}]}]}`
	if string(got) != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if b, err := Block("---\nname: x\n---\n", "hooks"); b != nil || err != nil {
		t.Fatalf("absent = %s, %v", b, err)
	}
}
