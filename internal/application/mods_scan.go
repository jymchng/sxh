package application

// plugin-authoring's secret scan, mcp__plugin-authoring__scan_secrets
// (Claude Code 2.1.341, checked live 2026-12-10): offered, deferred
// behind ToolSearch, once the plugin-authoring skill loaded; it asks before it reads a folder ("A yes holds for this folder
// until /clear or Claude Code restarts") and answers internal/mods/
// secrets' report.

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"sync"

	"github.com/sxh-io/sxh/internal/mods/secrets"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace"
)

// MetaModsScan marks a session whose plugin-authoring skill loaded: its
// model is offered the secret scan.
const MetaModsScan = "mods_scan_secrets"

// ScanSecretsTool is the scan's tool name.
const ScanSecretsTool = "mcp__plugin-authoring__scan_secrets"

const (
	scanServer       = "plugin-authoring"
	scanInstructions = "Tools registered by the cc-plugin-plugin-authoring plugin through $.tool.register."
	scanDescription  = "Scans the files in a mod's folder, before the mod is shared, for known key and token formats, reading them as they are on disk now (it runs no git and reads nothing in .git). Starts and ends its answer with a Result: line. Names the files with a possible secret and the kind of secret, never the value (up to 100; the rest are counted), and the files and folders it did not scan and why (up to 30; the rest are counted), and says where the folder was too large to look at in full; a file name that holds a secret is shown as <name holding a secret>. Reads only; changes nothing."
	scanSchema       = `{"type":"object","properties":{"folder":{"type":"string","description":"The mod's folder, as an absolute path: the top folder of its git repository"}},"required":["folder"]}`
	scanQuestion     = "Scan the files in this folder for keys and tokens before the mod is shared?\nFolder: %s\nThe scan reads each file in the folder and its subfolders, except .git, and reports only which files may hold one and what kind, never the value. A yes holds for this folder until /clear or Claude Code restarts."
	scanYes          = "Scan it"
	scanNo           = "Don't scan"
)

// scanApproved are the folders a person let the scan read, by session.
var scanApproved sync.Map // session id -> *sync.Map of folder -> true

// ToolServer is a server the tools of a mod show under.
type ToolServer struct{ Name, Instructions string }

// ModsToolServers are the servers of the session's mod-registered tools,
// for the MCP server instructions.
func (s *Services) ModsToolServers(ctx context.Context, sessionID string) []ToolServer {
	if !s.scanOffered(ctx, sessionID) {
		return nil
	}
	return []ToolServer{{scanServer, scanInstructions}}
}

func (s *Services) scanOffered(ctx context.Context, sessionID string) bool {
	if sessionID == "" {
		return false
	}
	sess, err := s.SessionGet(ctx, sessionID)
	return err == nil && sess.Metadata[MetaModsScan] == "on"
}

// scanArmed: the skill's own prompt goes to the model first; the scan is
// offered from the request after it (2.1.354, live, zpa).
const scanArmed = "armed"

// armScan offers the scan to the session: from its next model call when
// the model loaded the skill, from the one after when the user ran it.
func (s *Services) armScan(ctx context.Context, sessionID string) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil || sess.Metadata[MetaModsScan] != "" {
		return
	}
	state := scanArmed
	if _, inCall := tools.CallFrom(ctx); inCall {
		state = "on"
	}
	s.setScan(ctx, sessionID, state)
}

// scanAfterCall offers an armed scan once the model was called.
func (s *Services) scanAfterCall(ctx context.Context, sessionID string) {
	if sess, err := s.SessionGet(ctx, sessionID); err == nil && sess.Metadata[MetaModsScan] == scanArmed {
		s.setScan(ctx, sessionID, "on")
	}
}

// scanFilter takes the scan out of the tools until it is offered: the
// skill may load in the middle of a turn, whose tools are made before.
func (m *modsModule) scanFilter(ctx context.Context, info agent.TurnInfo, defs []tools.Definition) []tools.Definition {
	i := slices.IndexFunc(defs, func(d tools.Definition) bool { return d.Name == ScanSecretsTool })
	if i < 0 || m.s.scanOffered(ctx, info.SessionID) {
		return defs
	}
	return slices.Delete(slices.Clone(defs), i, i+1)
}

func (s *Services) setScan(ctx context.Context, sessionID, state string) {
	if _, err := s.modsMetadata(ctx, sessionID, map[string]string{MetaModsScan: state}); err != nil {
		s.log.Warn("mods: secret scan", "session", sessionID, "err", err)
	}
}

func (m *modsModule) scanProvider(_ *workspace.Workspace, info builtin.SessionInfo) ([]tools.Tool, error) {
	if info.SessionID == "" {
		return nil, nil
	}
	return []tools.Tool{&scanTool{s: m.s, sessionID: info.SessionID, cwd: info.WorkspacePath}}, nil
}

type scanTool struct {
	s         *Services
	sessionID string
	cwd       string
}

func (t *scanTool) Definition() tools.Definition {
	return tools.Definition{Name: ScanSecretsTool, Description: scanDescription, InputSchema: json.RawMessage(scanSchema),
		Effects: []tools.Effect{tools.EffectRead}, ResourceKey: "folder", ConcurrencySafe: true}
}

func (t *scanTool) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var in struct {
		Folder string `json:"folder"`
	}
	_ = json.Unmarshal(input, &in)
	folder := in.Folder
	if !filepath.IsAbs(folder) {
		folder = filepath.Join(t.cwd, folder)
	}
	folder = filepath.Clean(folder)
	ok, _ := scanApproved.LoadOrStore(t.sessionID, &sync.Map{})
	approved := ok.(*sync.Map)
	if _, yes := approved.Load(folder); !yes {
		callID := ""
		if cc, found := tools.CallFrom(ctx); found {
			callID = cc.CallID
		}
		answer, err := t.s.askOne(ctx, t.sessionID, callID, sprintf(scanQuestion, folder), "Secret scan", []string{scanYes, scanNo})
		if err != nil || answer != scanYes {
			return tools.Result{Output: secrets.Refused(`the person did not choose "` + scanYes + `" when asked whether the scan may read ` + folder)}, nil
		}
		approved.Store(folder, true)
	}
	r, err := secrets.Scan(folder)
	if err != nil {
		return tools.Result{Output: secrets.Refused(err.Error())}, nil
	}
	return tools.Result{Output: r.Text()}, nil
}

// modsMetadata merges daemon-kept session metadata (keys clients cannot
// set with merge_metadata).
func (s *Services) modsMetadata(ctx context.Context, sessionID string, kv map[string]string) (any, error) {
	return s.askActor(ctx, sessionID, msgUpdateSession{Merge: kv})
}
