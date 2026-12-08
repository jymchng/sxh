package server

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/pages"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// Artifact pages (docs/protocol/cloudtools.md): the pages the Artifact
// tool published, for clients (the TUI's /artifacts), and their comment
// threads (a person's comments, which can send a thread to Claude).
func init() {
	RegisterRoutes("pages", pageRoutes)
	RegisterFeatures(FeatureArtifactPages)
}

// FeatureArtifactPages advertises page.* and the Artifact tool.
const FeatureArtifactPages = "artifact_pages"

// PageDTO is a page in page.list and page.get.
type PageDTO struct {
	ID          string   `json:"id"`
	URL         string   `json:"url"`
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty"`
	Icon        string   `json:"icon,omitempty"`
	Version     int      `json:"version"`
	CreatedAt   string   `json:"created_at"`
	UpdatedAt   string   `json:"updated_at"`
	SessionID   string   `json:"session_id,omitempty"`
	Files       []string `json:"files,omitempty"`
}

func pageDTO(ctx context.Context, pm *application.PagesModule, sessionID string, p *pages.Page, files bool) PageDTO {
	d := PageDTO{ID: p.ID, URL: pm.Link(ctx, sessionID, p.ID), Title: p.Title, Description: p.Description, Icon: p.Icon,
		Version: p.Version, CreatedAt: p.CreatedAt.Format(timeLayout), UpdatedAt: p.UpdatedAt.Format(timeLayout), SessionID: p.SessionID}
	if files {
		d.Files = p.Paths()
	}
	return d
}

const timeLayout = "2006-01-02T15:04:05Z07:00"

func pagesMod(s *Server) (*application.PagesModule, *jsonrpc.Error) {
	pm := application.PagesOf(s.App())
	if pm == nil {
		return nil, jsonrpc.Unavailable("artifact pages are not loaded")
	}
	return pm, nil
}

type pageParams struct {
	ID        string `json:"id"`
	URL       string `json:"url"`
	SessionID string `json:"session_id"`
}

func (p pageParams) id() (string, *jsonrpc.Error) {
	for _, v := range []string{p.ID, p.URL} {
		if id, ok := pages.IDOf(v); ok {
			return id, nil
		}
	}
	return "", jsonrpc.InvalidParams("id (or url) must name an artifact")
}

func pageErr(err error) *jsonrpc.Error {
	switch {
	case errors.Is(err, pages.ErrNotFound):
		return jsonrpc.NotFound("no such artifact")
	case errors.Is(err, pages.ErrNoThread):
		return jsonrpc.NotFound("no such comment thread")
	}
	return jsonrpc.InvalidParams(err.Error())
}

func pageRoutes(s *Server) []RouteSpec {
	ctl := attachment.Controller
	return []RouteSpec{
		{Method: methods.PageList, Transport: ctl, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p pageParams
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			pm, rerr := pagesMod(s)
			if rerr != nil {
				return nil, rerr
			}
			list, err := pm.Store().List()
			if err != nil {
				return nil, jsonrpc.InternalError(err.Error())
			}
			out := make([]PageDTO, 0, len(list))
			for _, pg := range list {
				out = append(out, pageDTO(ctx, pm, p.SessionID, pg, false))
			}
			// available: sxh can serve this session's pages (the /config
			// Artifacts row is shown only then, as in Claude Code).
			return map[string]any{"pages": out, "available": pm.Available(ctx, p.SessionID)}, nil
		}},
		{Method: methods.PageGet, Transport: ctl, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p pageParams
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			id, rerr := p.id()
			if rerr != nil {
				return nil, rerr
			}
			pm, rerr := pagesMod(s)
			if rerr != nil {
				return nil, rerr
			}
			pg, err := pm.Store().Get(id)
			if err != nil {
				return nil, pageErr(err)
			}
			return pageDTO(ctx, pm, p.SessionID, pg, true), nil
		}},
		{Method: methods.PageDelete, Transport: attachment.Admin, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				pageParams
				PublishDir string `json:"publish_dir"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			id, rerr := p.id()
			if rerr != nil {
				return nil, rerr
			}
			pm, rerr := pagesMod(s)
			if rerr != nil {
				return nil, rerr
			}
			if err := pm.Store().Delete(id, p.PublishDir); err != nil {
				return nil, pageErr(err)
			}
			return map[string]any{"deleted": true}, nil
		}},
		{Method: methods.PageCommentList, Transport: ctl, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p pageParams
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			id, rerr := p.id()
			if rerr != nil {
				return nil, rerr
			}
			pm, rerr := pagesMod(s)
			if rerr != nil {
				return nil, rerr
			}
			ts, err := pm.Store().Threads(id)
			if err != nil {
				return nil, pageErr(err)
			}
			if ts == nil {
				ts = []*pages.Thread{}
			}
			return map[string]any{"threads": ts}, nil
		}},
		{Method: methods.PageCommentAdd, Transport: ctl, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				pageParams
				ThreadID     string `json:"thread_id"`
				Text         string `json:"text"`
				Author       string `json:"author"`
				Path         string `json:"path"`
				Anchor       string `json:"anchor"`
				SendToClaude bool   `json:"send_to_claude"`
				Reopen       bool   `json:"reopen"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			id, rerr := p.id()
			if rerr != nil {
				return nil, rerr
			}
			pm, rerr := pagesMod(s)
			if rerr != nil {
				return nil, rerr
			}
			if p.Reopen && p.ThreadID != "" && p.Text == "" {
				th, err := pm.Store().Reopen(id, p.ThreadID)
				if err != nil {
					return nil, pageErr(err)
				}
				return th, nil
			}
			th, err := pm.Store().AddComment(id, pages.CommentRequest{ThreadID: p.ThreadID, Author: p.Author, Text: p.Text,
				Path: p.Path, Anchor: p.Anchor, SentToClaude: p.SendToClaude})
			if err != nil {
				return nil, pageErr(err)
			}
			return th, nil
		}},
	}
}
