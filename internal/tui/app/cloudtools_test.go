package app

import (
	"encoding/json"
	"testing"
)

// ART-11: /artifacts picks by number, id, or this session's latest.
func TestPickArtifact(t *testing.T) {
	pages := []artifactPage{{ID: "a", URL: "u-a", SessionID: "s2"}, {ID: "b", URL: "u-b", SessionID: "s1"}}
	if p, _ := pickArtifact(pages, nil, "s1"); p.ID != "b" {
		t.Fatal("this session's latest")
	}
	if p, _ := pickArtifact(pages, nil, "s9"); p.ID != "a" {
		t.Fatal("latest")
	}
	if p, _ := pickArtifact(pages, []string{"2"}, ""); p.ID != "b" {
		t.Fatal("by number")
	}
	if _, ok := pickArtifact(pages, []string{"3"}, ""); ok {
		t.Fatal("out of range")
	}
	if p, _ := pickArtifact(pages, []string{"u-a"}, ""); p.ID != "a" {
		t.Fatal("by url")
	}
}

// ART-12, DSYNC-06: the parentheses of the transcript rows.
func TestCloudToolArgs(t *testing.T) {
	for in, want := range map[string]string{
		`{"file_path":"r.html"}`: "r.html",
		`{"action":"read_db","db_op":"get","collection":"c","doc_id":"d","url":"U"}`: "read_db get c/d · U",
		`{"action":"comments","url":"U"}`:                                            "comments U",
	} {
		if got := artifactArg(json.RawMessage(in)); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		`{"method":"write_files","files":[{},{}]}`:                  "Write 2 files from disk",
		`{"method":"finalize_plan","projectId":"0123456789abcdef"}`: "01234567…",
		`{"method":"get_file","path":"a.css"}`:                      "Read a.css",
		`{"method":"create_project","name":"Acme"}`:                 `Create project "Acme"`,
	} {
		if got := designArg(json.RawMessage(in)); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		`{"method":"list_files"}`:                                   "Design: List project files",
		`{"method":"create_project","name":"Acme"}`:                 "Design: Create design system project",
		`{"method":"finalize_plan","writes":["a"],"deletes":[]}`:    "Design: Upload design system files",
		`{"method":"finalize_plan","writes":["a"],"deletes":["b"]}`: "Design: Upload and delete design system files",
	} {
		if got := designTitle(json.RawMessage(in)); got != want {
			t.Errorf("title %s: %q, want %q", in, got, want)
		}
	}
}
