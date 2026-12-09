package server

// runtime.heapdump: a heap profile of the daemon for the /heapdump
// command (CMD-43). Contract: docs/protocol.md "Runtime".

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/heapdump"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
	"github.com/sxh-io/sxh/internal/version"
)

// FeatureHeapDump advertises runtime.heapdump.
const FeatureHeapDump = "heap_dump"

func init() {
	RegisterRoutes("heapdump", heapdumpRoutes)
	RegisterFeatures(FeatureHeapDump)
}

// heapdumpDir is where the daemon writes its dump.
var heapdumpDir = func() string { return heapdump.Dir("") }

// SetHeapdumpDirForTest replaces the folder of the dumps and returns the
// function that restores it. Tests only.
func SetHeapdumpDirForTest(fn func() string) (restore func()) {
	old := heapdumpDir
	heapdumpDir = fn
	return func() { heapdumpDir = old }
}

func heapdumpRoutes(*Server) []RouteSpec {
	return []RouteSpec{
		{Method: methods.RuntimeHeapdump, Transport: attachment.Controller, Concurrent: true, Handler: func(_ context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				Name string `json:"name"`
			}
			if len(params) > 0 && json.Unmarshal(params, &p) != nil {
				return nil, jsonrpc.InvalidParams("params must be an object {name?}")
			}
			// The file is named by the daemon: the name is only a label
			// (path separators are replaced) and the folder is the
			// daemon user's Desktop or home.
			name := "sxh-daemon"
			if p.Name != "" {
				name = p.Name + "-sxh-daemon"
			}
			r, err := heapdump.Write(heapdumpDir(), name, "sxh-daemon", version.String())
			if err != nil {
				return nil, jsonrpc.Unavailable("Couldn't create heap dump: " + err.Error())
			}
			return map[string]any{
				"heap_path": r.HeapPath, "diag_path": r.DiagPath, "diagnostics": r.Diagnostics,
				"report": heapdump.Report(r.Diagnostics),
			}, nil
		}},
	}
}
