package memory

import (
	"strings"
	"testing"
)

func TestRememberTypedLine(t *testing.T) {
	got, err := RememberTypedLine("2026-12-03", "feedback", "  prefer   tabs ")
	if err != nil || got != "- 2026-12-03 (feedback): prefer tabs\n" {
		t.Fatalf("%q %v", got, err)
	}
	if got, _ := RememberTypedLine("2026-12-03", "", "x"); got != "- 2026-12-03: x\n" {
		t.Fatalf("untyped %q", got)
	}
	if _, err := RememberTypedLine("2026-12-03", "secret", "x"); err == nil {
		t.Fatal("unknown type accepted")
	}
}

func TestNearDuplicates(t *testing.T) {
	index := strings.Join([]string{
		"# Memory",
		"- 2026-12-01: prefer tabs over spaces",
		"- 2026-12-02 (feedback): Prefer tabs over spaces in Go files",
		"- run make test before committing",
		"- [Deploy](deploy.md) — how releases go out",
		"not a list item: prefer tabs over spaces",
	}, "\n")
	got := NearDuplicates(index, "prefer tabs over spaces")
	if len(got) != 2 || !strings.Contains(got[0], "2026-12-01") || !strings.Contains(got[1], "Go files") {
		t.Fatalf("near duplicates %q", got)
	}
	if got := NearDuplicates(index, "something unrelated entirely"); got != nil {
		t.Fatalf("unrelated %q", got)
	}
	var many []string
	for i := 0; i < 6; i++ {
		many = append(many, "- same note here")
	}
	if got := NearDuplicates(strings.Join(many, "\n"), "same note here"); len(got) != MaxNearDuplicates {
		t.Fatalf("cap %d", len(got))
	}
}
