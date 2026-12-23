package server

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// Memory files. Protocol: docs/protocol/memory.md.

func init() {
	RegisterRoutes("memory", memoryRoutes)
	RegisterFeatures("memory", "memory_index_over")
}

// memoryFileParams are the params of memory.get/put/delete.
type memoryFileParams struct {
	SessionID  string `json:"session_id"`
	Scope      string `json:"scope"`
	Path       string `json:"path"`
	Content    string `json:"content"`
	CreateOnly bool   `json:"create_only"`
}

func decodeMemoryFile(params json.RawMessage) (*memoryFileParams, *jsonrpc.Error) {
	var p memoryFileParams
	if rerr := sessionIDParam(params, &p); rerr != nil {
		return nil, rerr
	}
	if p.Scope == "" || p.Path == "" {
		return nil, jsonrpc.InvalidParams("scope and path are required")
	}
	return &p, nil
}

func memoryRoutes(s *Server) []RouteSpec {
	app := s.App()
	ctl := attachment.Controller
	return []RouteSpec{
		{Method: methods.MemoryList, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
			}
			if rerr := sessionIDParam(params, &p); rerr != nil {
				return nil, rerr
			}
			l, err := app.MemoryList(ctx, p.SessionID)
			if err != nil {
				return nil, MapError(err)
			}
			out := dto.FromMemoryList(l.Entries, l.Roots)
			out.IndexOver = l.IndexOver
			return out, nil
		}},
		{Method: methods.MemoryGet, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			p, rerr := decodeMemoryFile(params)
			if rerr != nil {
				return nil, rerr
			}
			content, e, err := app.MemoryGet(ctx, p.SessionID, p.Scope, p.Path)
			if err != nil {
				return nil, MapError(err)
			}
			return &dto.MemoryFile{Scope: e.Scope, Path: e.Path, Content: content, Bytes: e.Bytes, ModifiedAt: e.ModifiedAt.UTC()}, nil
		}},
		{Method: methods.MemoryPut, Role: ctl, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			p, rerr := decodeMemoryFile(params)
			if rerr != nil {
				return nil, rerr
			}
			e, created, err := app.MemoryPut(ctx, p.SessionID, p.Scope, p.Path, p.Content, p.CreateOnly, ClientIDFrom(ctx))
			if err != nil {
				return nil, MapError(err)
			}
			return &dto.MemoryPut{Entry: dto.FromMemoryEntry(e), Created: created}, nil
		}},
		{Method: methods.MemoryDelete, Role: ctl, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			p, rerr := decodeMemoryFile(params)
			if rerr != nil {
				return nil, rerr
			}
			deleted, err := app.MemoryDelete(ctx, p.SessionID, p.Scope, p.Path, ClientIDFrom(ctx))
			if err != nil {
				return nil, MapError(err)
			}
			return &dto.MemoryDelete{Deleted: deleted}, nil
		}},
		{Method: methods.MemoryRemember, Role: ctl, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				Text      string `json:"text"`
				Scope     string `json:"scope"`
				Type      string `json:"type"`
				Check     bool   `json:"check"`
			}
			if rerr := sessionIDParam(params, &p); rerr != nil {
				return nil, rerr
			}
			r, err := app.MemoryRememberTyped(ctx, p.SessionID, p.Scope, p.Type, p.Text, ClientIDFrom(ctx), p.Check)
			if err != nil {
				return nil, MapError(err)
			}
			dups := r.NearDuplicates
			if dups == nil {
				dups = []string{}
			}
			out := &dto.MemoryRemember{Scope: r.Entry.Scope, Path: r.Entry.Path, Line: r.Line, Saved: r.Saved, NearDuplicates: dups}
			if r.Saved {
				out.Entry = dto.FromMemoryEntry(r.Entry)
			} else if out.Scope == "" {
				out.Scope, out.Path = p.Scope, "MEMORY.md"
				if out.Scope == "" {
					out.Scope = "project"
				}
			}
			return out, nil
		}},
	}
}
