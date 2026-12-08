package pages

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

// RoutePrefix is where the daemon's HTTP server serves pages:
// /artifact/<id>/ is the page, /artifact/<id>/<path> its files.
const RoutePrefix = "/artifact/"

// CSP is the pages' Content-Security-Policy: Claude Code's viewer rules
// (scripts from five CDNs, stylesheets and fonts from Google Fonts,
// no outside fetches), in a sandbox without allow-same-origin so a page
// can never act as the daemon's own origin. The page's database and
// comments are reached on the same server ('self').
const CSP = "default-src 'none'; " +
	"script-src 'unsafe-inline' 'unsafe-eval' https://cdnjs.cloudflare.com https://cdn.jsdelivr.net/npm/ https://unpkg.com https://cdn.tailwindcss.com https://code.jquery.com 'self'; " +
	"style-src 'unsafe-inline' https://fonts.googleapis.com 'self'; " +
	"font-src https://fonts.gstatic.com data: 'self'; " +
	"img-src 'self' data: blob:; media-src 'self' data: blob:; " +
	"connect-src 'self'; frame-src 'none'; form-action 'none'; base-uri 'none'; " +
	"sandbox allow-scripts allow-forms allow-popups allow-popups-to-escape-sandbox"

// Handler serves pages, their files, their database and comments.
// The id in the URL is the access key; no other check is made.
func (s *Store) Handler() http.Handler {
	return http.HandlerFunc(s.serve)
}

func (s *Store) serve(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, RoutePrefix)
	id, sub, hasSlash := strings.Cut(rest, "/")
	if !ValidID(id) {
		http.NotFound(w, r)
		return
	}
	if !hasSlash {
		http.Redirect(w, r, RoutePrefix+id+"/", http.StatusMovedPermanently)
		return
	}
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Robots-Tag", "noindex")
	switch {
	case sub == "_db" || strings.HasPrefix(sub, "_db/"):
		s.serveDB(w, r, id, strings.TrimPrefix(strings.TrimPrefix(sub, "_db"), "/"))
		return
	case sub == "_comments":
		s.serveComments(w, r, id)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if sub == "" {
		sub = PageFile
	}
	b, f, err := s.ReadFile(id, sub)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	h.Set("Content-Type", f.ContentType)
	h.Set("Content-Security-Policy", CSP)
	_, _ = w.Write(b)
}

func cors(w http.ResponseWriter, r *http.Request) bool {
	h := w.Header()
	// A sandboxed page has an opaque origin ("null"): its requests to
	// its own database are cross-origin.
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Allow-Methods", "GET, PUT, PATCH, DELETE, POST")
	h.Set("Access-Control-Allow-Headers", "Content-Type")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return true
	}
	return false
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// serveDB: GET _db/<collection> lists, GET _db/<collection>/<doc> reads,
// PUT sets, PATCH updates, DELETE deletes.
func (s *Store) serveDB(w http.ResponseWriter, r *http.Request, id, p string) {
	if cors(w, r) {
		return
	}
	segs := strings.Split(p, "/")
	if p == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "a collection path is required"})
		return
	}
	isDoc := len(segs)%2 == 0
	coll, doc := p, ""
	if isDoc {
		coll, doc = strings.Join(segs[:len(segs)-1], "/"), segs[len(segs)-1]
	}
	switch {
	case r.Method == http.MethodGet && !isDoc:
		q := Query{Cursor: r.URL.Query().Get("cursor")}
		docs, next, err := s.DBList(id, coll, q)
		if err != nil {
			dbErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"documents": docs, "next_cursor": next})
	case r.Method == http.MethodGet:
		d, err := s.DBGet(id, coll, doc)
		if err != nil {
			dbErr(w, err)
			return
		}
		if d == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such document"})
			return
		}
		writeJSON(w, http.StatusOK, d)
	case isDoc && (r.Method == http.MethodPut || r.Method == http.MethodPatch || r.Method == http.MethodDelete):
		op := map[string]string{http.MethodPut: "set", http.MethodPatch: "update", http.MethodDelete: "delete"}[r.Method]
		wr := Write{Op: op, Collection: coll, DocID: doc}
		if op != "delete" {
			body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20+1))
			if err != nil || len(body) > 1<<20 {
				writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "a document is at most 1 MiB"})
				return
			}
			if err := json.Unmarshal(body, &wr.Data); err != nil || wr.Data == nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the body must be a JSON object"})
				return
			}
		}
		if err := s.DBWrite(id, []Write{wr}); err != nil {
			dbErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

func dbErr(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
}

// serveComments: GET lists the threads, POST adds a viewer's comment
// ({thread_id?, text, author?, path?, anchor?, send_to_claude?}).
func (s *Store) serveComments(w http.ResponseWriter, r *http.Request, id string) {
	if cors(w, r) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		ts, err := s.Threads(id)
		if err != nil {
			dbErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"threads": ts})
	case http.MethodPost:
		var req struct {
			ThreadID     string `json:"thread_id"`
			Text         string `json:"text"`
			Author       string `json:"author"`
			Path         string `json:"path"`
			Anchor       string `json:"anchor"`
			SendToClaude bool   `json:"send_to_claude"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the body must be a JSON object"})
			return
		}
		th, err := s.AddComment(id, CommentRequest{ThreadID: req.ThreadID, Author: req.Author, Text: req.Text,
			Path: req.Path, Anchor: req.Anchor, SentToClaude: req.SendToClaude})
		if err != nil {
			dbErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, th)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}
