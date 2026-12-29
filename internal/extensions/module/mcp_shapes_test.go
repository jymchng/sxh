package extmodule

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
)

const onePixelPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

// HEAD-45: the result of an MCP call in every shape Claude Code 2.1.358
// was seen to give it (live, probes mc, md and me of round 7; parity
// run oddmcp).
func TestMCPCallResultShapes(t *testing.T) {
	text := func(s string) mcp.Content { return mcp.Content{Type: "text", Text: s} }
	dir := t.TempDir()

	// A structured content is what the model reads, beside any block.
	res := callResultIn("odd", "both", dir, mcp.CallResult{Content: []mcp.Content{text("txt")}, StructuredContent: json.RawMessage(`{"n": 7}`),
		Meta: map[string]json.RawMessage{"k": json.RawMessage(`"v"`)}}, nil)
	if res.Output != `{"n":7}` || res.Parts != nil || res.IsError || string(res.Data[DataMCPStructured].(json.RawMessage)) != `{"n":7}` || res.Data[DataMCPMeta] == nil {
		t.Errorf("structured: %+v", res)
	}
	// One that is not an object is the validator's error.
	res = callResultIn("odd", "s", dir, mcp.CallResult{Content: []mcp.Content{text("txt")}, StructuredContent: json.RawMessage(`null`)}, nil)
	want := "MCP server \"odd\" returned a malformed result that failed schema validation: Invalid result for tools/call: [\n  {\n    \"expected\": \"record\",\n    \"code\": \"invalid_type\",\n    \"path\": [\n      \"structuredContent\"\n    ],\n    \"message\": \"Invalid input: expected record, received null\"\n  }\n]"
	if res.Output != want || !res.IsError || res.Data["call_failed"] != true || res.Data[DataMCPErrorSource] != "downstream_error" {
		t.Errorf("malformed: %+v", res)
	}
	// The tool's own failure: its texts, one a line; its structured
	// content is not read; nothing said is "Unknown error".
	res = callResultIn("odd", "fail", dir, mcp.CallResult{IsError: true, Content: []mcp.Content{text("bad one"), text("bad two")}, StructuredContent: json.RawMessage(`{"e":1}`)}, nil)
	if res.Output != "bad one\nbad two" || !res.IsError || res.Parts != nil || res.Data[DataMCPErrorSource] != "downstream_error" || res.Data["call_failed"] != nil {
		t.Errorf("failure: %+v", res)
	}
	if res = callResultIn("odd", "fail", dir, mcp.CallResult{IsError: true}, nil); res.Output != "Unknown error" {
		t.Errorf("empty failure: %q", res.Output)
	}
	// A failure with a picture keeps it, after its text.
	res = callResultIn("odd", "fail", dir, mcp.CallResult{IsError: true, Content: []mcp.Content{text("bad"), {Type: "image", Data: onePixelPNG, MimeType: "image/png"}}}, nil)
	if res.Output != "bad" || len(res.Parts) != 2 || res.Parts[0].Text != "bad" || res.Parts[1].Type != tools.PartImage {
		t.Errorf("failure with a picture: %+v", res)
	}
	// Where a failed call points.
	for source, err := range map[string]error{
		"downstream_error":       &mcp.RPCError{Code: -32000, Message: "rpc went wrong"},
		"downstream_unreachable": &mcp.CallTimeoutError{Server: "odd", Tool: "t", After: time.Second},
		"other":                  context.Canceled,
	} {
		if res := callResultIn("odd", "t", dir, mcp.CallResult{}, err); res.Data[DataMCPErrorSource] != source {
			t.Errorf("%v: source %v, want %s", err, res.Data[DataMCPErrorSource], source)
		}
	}
	if res := callResultIn("odd", "t", dir, mcp.CallResult{}, mcp.ErrClosed); res.Data[DataMCPErrorSource] != "downstream_unreachable" {
		t.Errorf("closed: %v", res.Data[DataMCPErrorSource])
	}

	// Binary content is saved and the text says where.
	res = callResultIn("odd", "bin", dir, mcp.CallResult{Content: []mcp.Content{
		{Type: "audio", Data: "AAEC", MimeType: "audio/wav"},
		{Type: "resource", Resource: &mcp.ResourceContent{URI: "file:///b.bin", MimeType: "application/octet-stream", Blob: "AAEC"}},
	}}, nil)
	audio := regexp.MustCompile(`^\[Audio from odd\] Binary content \(audio/wav, 3 bytes\) saved to (\S+/mcp-odd-blob-\d+-[0-9a-f]{6}\.wav)$`)
	blob := regexp.MustCompile(`^\[Resource from odd at file:///b\.bin\] Binary content \(application/octet-stream, 3 bytes\) saved to (\S+/mcp-odd-blob-\d+-[0-9a-f]{6}\.bin)$`)
	if len(res.Parts) != 2 || !audio.MatchString(res.Parts[0].Text) || !blob.MatchString(res.Parts[1].Text) || res.Output != res.Parts[0].Text+"\n"+res.Parts[1].Text {
		t.Fatalf("binary: %+v", res)
	}
	if b, err := os.ReadFile(audio.FindStringSubmatch(res.Parts[0].Text)[1]); err != nil || string(b) != "\x00\x01\x02" {
		t.Errorf("saved audio: %q, %v", b, err)
	}
	// Without a folder it is described.
	if res := callResult("odd", "bin", mcp.CallResult{Content: []mcp.Content{{Type: "audio", Data: "AAEC", MimeType: "audio/wav"}}}, nil); res.Output != "[audio audio/wav, 4 base64 bytes omitted]" {
		t.Errorf("binary without a folder: %q", res.Output)
	}
	// A resource that is a picture: where it is from, then the image.
	res = callResultIn("odd", "pic", dir, mcp.CallResult{Content: []mcp.Content{
		{Type: "resource", Resource: &mcp.ResourceContent{URI: "file:///p.png", MimeType: "image/png", Blob: onePixelPNG}}}}, nil)
	if len(res.Parts) != 2 || res.Parts[0].Text != "[Resource from odd at file:///p.png] " || res.Parts[1].Type != tools.PartImage || res.Parts[1].Data != onePixelPNG {
		t.Errorf("picture resource: %+v", res.Parts)
	}
	// Links to resources are listed, and a text that says nothing is
	// not sent.
	res = callResultIn("odd", "link", dir, mcp.CallResult{Content: []mcp.Content{
		{Type: "resource_link", URI: "file:///y.txt", Name: "y.txt"}, text(""),
		{Type: "resource_link", URI: "https://example.com/z", Name: "z", Title: "Zed", MimeType: "text/html", Description: "d"},
	}}, nil)
	links, _ := json.Marshal(res.Data[DataMCPResourceLinks])
	if string(links) != `[{"name":"y.txt","uri":"file:///y.txt"},{"description":"d","mimeType":"text/html","name":"z","title":"Zed","uri":"https://example.com/z"}]` {
		t.Errorf("links: %s", links)
	}
	if len(res.Parts) != 2 || res.Parts[0].Text != "[Resource link: y.txt] file:///y.txt" || res.Parts[1].Text != "[Resource link: z] https://example.com/z (d)" {
		t.Errorf("link parts: %+v", res.Parts)
	}
	res = callResultIn("odd", "ws", dir, mcp.CallResult{Content: []mcp.Content{text("  \n "), text(" padded ")}}, nil)
	if len(res.Parts) != 1 || res.Parts[0].Text != " padded " {
		t.Errorf("white space: %+v", res.Parts)
	}
}

// HEAD-45: the note about a schema that was not loaded follows the
// first failure of each tool (Claude Code 2.1.358, live, probe me of
// round 7: f1, f1, f2, f1), and ends the text block of a failure with
// pictures.
func TestNotLoadedHintOncePerTool(t *testing.T) {
	m := &Module{}
	m.search.init()
	m.search.unloaded["s1"] = map[string]tools.Definition{}
	for _, n := range []string{"mcp__odd__f1", "mcp__odd__f2"} {
		m.search.unloaded["s1"][n] = tools.Definition{Name: n, InputSchema: json.RawMessage(`{"type":"object","properties":{}}`)}
	}
	var hinted []bool
	for _, n := range []string{"f1", "f1", "f2", "f1"} {
		res := callResult("odd", n, mcp.CallResult{IsError: true, Content: []mcp.Content{{Type: "text", Text: "failed"}, {Type: "image", Data: onePixelPNG, MimeType: "image/png"}}}, nil)
		m.notLoadedFailed(context.Background(), &agent.ToolCallInfo{TurnInfo: agent.TurnInfo{SessionID: "s1"}, Name: "mcp__odd__" + n}, &res)
		got := strings.Contains(res.Output, "This tool's input schema was not in your prompt")
		if res.Parts[0].Text != res.Output || got != strings.Contains(res.Parts[0].Text, "select:mcp__odd__"+n) {
			t.Errorf("%s: the text block %q does not follow the output %q", n, res.Parts[0].Text, res.Output)
		}
		hinted = append(hinted, got)
	}
	if len(hinted) != 4 || !hinted[0] || hinted[1] || !hinted[2] || hinted[3] {
		t.Errorf("hints: %v, want the first failure of each tool", hinted)
	}
}
