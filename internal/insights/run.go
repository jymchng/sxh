package insights

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// SessionInfo is one listed session: its id and last change, in
// milliseconds.
type SessionInfo struct {
	ID    string
	Mtime int64
}

// Source lists and loads the sessions to analyze.
type Source interface {
	// List returns every session, most recently changed first.
	List(ctx context.Context) ([]SessionInfo, error)
	// Load reads one session's transcript.
	Load(ctx context.Context, id string) (*Log, error)
}

// Options configure Run.
type Options struct {
	// Dir is the usage-data directory (<sxh home>/usage-data).
	Dir    string
	Model  Model
	Source Source
	Gates  Gates
	// Now stamps the report file name (time.Now when zero).
	Now time.Time
}

// Result is what Run produced.
type Result struct {
	Data     Data
	Insights *Insights
	HTMLPath string
	Reco     *Reco
	Facets   map[string]*Facets
}

const (
	maxNewMetas   = 200 // g
	maxNewFacets  = 50  // C
	listBatch     = 50  // Le
	loadBatch     = 10  // D
	facetBatch    = 50  // q
	trustedMetaAt = 3 * recentSessions
)

// jsonMarker are texts that mark sessions /insights itself ran.
var jsonMarkers = []string{"RESPOND WITH ONLY A VALID JSON OBJECT", "record_facets"}

// FacetsDir is the facets cache directory.
func FacetsDir(dir string) string { return filepath.Join(dir, "facets") }

func metaDir(dir string) string { return filepath.Join(dir, "session-meta") }

func writeJSON(dir, name string, v any) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, name), b, 0o600)
}

// loadMeta reads a cached session-meta record (Claude Code's Rt).
func loadMeta(dir, id string) *Meta {
	b, err := os.ReadFile(filepath.Join(metaDir(dir), id+".json"))
	if err != nil {
		return nil
	}
	var m Meta
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	m.normalize()
	return &m
}

// loadFacets reads cached facets (Claude Code's Et); an invalid file is
// deleted.
func loadFacets(dir, id string) *Facets {
	p := filepath.Join(FacetsDir(dir), id+".json")
	b, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	f, ok := parseFacets(b)
	if !ok {
		_ = os.Remove(p)
		return nil
	}
	var sid struct {
		SessionID string `json:"session_id"`
	}
	_ = json.Unmarshal(b, &sid)
	f.SessionID = sid.SessionID
	return f
}

// selfAnalysis reports whether a transcript is one of /insights' own
// model calls (Claude Code's k).
func selfAnalysis(l *Log) bool {
	for i, m := range l.Messages {
		if i >= 5 {
			break
		}
		if m.Role != "user" {
			continue
		}
		for _, t := range m.Texts {
			for _, marker := range jsonMarkers {
				if strings.Contains(t, marker) {
					return true
				}
			}
		}
	}
	return false
}

// warmupOnly reports whether a session's only goal is a cache warmup.
func warmupOnly(f *Facets) bool {
	if f == nil {
		return false
	}
	var goals []string
	for k, v := range f.GoalCategories {
		if v > 0 {
			goals = append(goals, k)
		}
	}
	return len(goals) == 1 && goals[0] == "warmup_minimal"
}

// Run builds the report (Claude Code's es).
func Run(ctx context.Context, o Options) (*Result, error) {
	if o.Model == nil || o.Source == nil {
		return nil, errors.New("insights: no model or session source")
	}
	sessions, err := o.Source.List(ctx)
	if err != nil {
		return nil, err
	}
	scanned := len(sessions)
	type pending struct {
		info   SessionInfo
		cached *Meta
	}
	var metas []Meta
	var load []pending
	fresh, stale := 0, 0
	for i, info := range sessions {
		cached := loadMeta(o.Dir, info.ID)
		trusted := cached != nil && (cached.BashWouldPromptCount != nil || i >= trustedMetaAt)
		switch {
		case trusted && (cached.TranscriptMtime == nil || *cached.TranscriptMtime >= info.Mtime):
			metas = append(metas, *cached)
		case cached == nil:
			if fresh < maxNewMetas {
				load = append(load, pending{info, nil})
				fresh++
			}
		case stale < maxNewMetas:
			load = append(load, pending{info, cached})
			stale++
		default:
			metas = append(metas, *cached)
		}
	}
	logs := map[string]*Log{}
	for b := 0; b < len(load); b += loadBatch {
		batch := load[b:min(b+loadBatch, len(load))]
		loaded := make([]*Log, len(batch))
		var wg sync.WaitGroup
		for i, p := range batch {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if l, err := o.Source.Load(ctx, p.info.ID); err == nil {
					loaded[i] = l
				}
			}()
		}
		wg.Wait()
		for i, p := range batch {
			l := loaded[i]
			if l == nil || selfAnalysis(l) || l.Created.IsZero() || l.Modified.IsZero() {
				if p.cached != nil {
					metas = append(metas, *p.cached)
				}
				continue
			}
			m := ExtractMeta(l)
			mt := p.info.Mtime
			m.TranscriptMtime = &mt
			_ = writeJSON(metaDir(o.Dir), m.SessionID+".json", m)
			metas = append(metas, m)
			logs[m.SessionID] = l
		}
	}
	// One record per session: the most complete.
	best := map[string]*Meta{}
	var order []string
	for i := range metas {
		m := metas[i]
		cur, ok := best[m.SessionID]
		if !ok {
			order = append(order, m.SessionID)
		}
		if better(m, cur) {
			best[m.SessionID] = &m
		}
	}
	metas = metas[:0]
	for _, id := range order {
		metas = append(metas, *best[id])
	}
	sort.SliceStable(metas, func(i, j int) bool { return metas[i].StartTime > metas[j].StartTime })
	var qualified []Meta
	for _, m := range metas {
		if m.UserMessageCount >= 2 && m.DurationMinutes >= 1 {
			qualified = append(qualified, m)
		}
	}
	facets := map[string]*Facets{}
	var facetOrder []string
	type job struct {
		log *Log
		id  string
	}
	var jobs []job
	for _, m := range qualified {
		if f := loadFacets(o.Dir, m.SessionID); f != nil {
			facets[m.SessionID] = f
			facetOrder = append(facetOrder, m.SessionID)
		} else if l := logs[m.SessionID]; l != nil && len(jobs) < maxNewFacets {
			jobs = append(jobs, job{l, m.SessionID})
		}
	}
	for b := 0; b < len(jobs); b += facetBatch {
		batch := jobs[b:min(b+facetBatch, len(jobs))]
		got := make([]*Facets, len(batch))
		var wg sync.WaitGroup
		for i, j := range batch {
			wg.Add(1)
			go func() {
				defer wg.Done()
				got[i] = ExtractFacets(ctx, o.Model, j.log, j.id)
			}()
		}
		wg.Wait()
		for i, j := range batch {
			if f := got[i]; f != nil {
				facets[j.id] = f
				facetOrder = append(facetOrder, j.id)
				_ = writeJSON(FacetsDir(o.Dir), j.id+".json", f)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var kept []Meta
	for _, m := range qualified {
		if !warmupOnly(facets[m.SessionID]) {
			kept = append(kept, m)
		}
	}
	keptFacets := map[string]*Facets{}
	all := make([]*Facets, 0, len(facetOrder))
	for _, id := range facetOrder {
		all = append(all, facets[id])
		if !warmupOnly(facets[id]) {
			keptFacets[id] = facets[id]
		}
	}
	data := Aggregate(kept, keptFacets)
	data.TotalSessionsScanned = scanned
	data.SessionsLeftOut = 0
	in := Sections(ctx, o.Model, data, all)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	reco := Recommend(data, o.Gates)
	now := o.Now
	if now.IsZero() {
		now = time.Now()
	}
	path, err := writeReport(o.Dir, ReportHTML(data, in, reco), now)
	if err != nil {
		return nil, err
	}
	return &Result{Data: data, Insights: in, HTMLPath: path, Reco: reco, Facets: keptFacets}, nil
}

// writeReport writes report-<stamp>.html and report.html (Claude Code's
// ut).
func writeReport(dir, html string, now time.Time) (string, error) {
	stamp := now.Format("2006-01-02-150405")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "report-"+stamp+".html")
	for _, p := range []string{path, filepath.Join(dir, "report.html")} {
		if err := os.WriteFile(p, []byte(html), 0o600); err != nil {
			return "", err
		}
	}
	return path, nil
}

// fileURL is a path's file:// URL.
func fileURL(p string) string {
	return (&url.URL{Scheme: "file", Path: filepath.ToSlash(p)}).String()
}

// glanceSummary is the At a Glance text of the reply prompt.
func glanceSummary(in *Insights) string {
	var g atAGlance
	if !in.Decode("at_a_glance", &g) {
		return "_No insights generated_"
	}
	return "## At a Glance\n\n" +
		when(g.WhatsWorking != "", "**What's working:** "+g.WhatsWorking+" See _Impressive Things You Did_.") + "\n\n" +
		when(g.WhatsHindering != "", "**What's hindering you:** "+g.WhatsHindering+" See _Where Things Go Wrong_.") + "\n\n" +
		when(g.QuickWins != "", "**Quick wins to try:** "+g.QuickWins+" See _Features to Try_.") + "\n\n" +
		when(g.AmbitiousWorkflows != "", "**Ambitious workflows:** "+g.AmbitiousWorkflows+" See _On the Horizon_.")
}

// NothingPrompt is the reply prompt when no session qualified.
func NothingPrompt(scanned int) string {
	return "The user just ran /insights, but no session qualified for analysis, so there is no report to share.\n\n" +
		"Respond with exactly the following, and nothing else. Do not add, omit, or reword any line:\n\n" +
		"There's nothing to report yet (" + localeInt(scanned) + " " + plural(scanned, "session") + " found).\n" +
		"/insights needs a session with at least two of your messages, lasting about a minute or more."
}

// Prompt is the text /insights hands to the conversation (Claude Code's
// getPromptForCommand and os).
func Prompt(r *Result, dir string) string {
	d := r.Data
	if d.TotalSessions == 0 {
		return NothingPrompt(d.TotalSessionsScanned)
	}
	sessions := strconv.Itoa(d.TotalSessions) + " " + plural(d.TotalSessions, "session")
	if d.TotalSessionsScanned > d.TotalSessions {
		sessions = localeInt(d.TotalSessionsScanned) + " sessions total · " + strconv.Itoa(d.TotalSessions) + " analyzed"
	}
	stats := strings.Join([]string{
		sessions,
		localeInt(d.TotalMessages) + " messages",
		fmt.Sprintf("%dh", int(roundHalfUp(d.TotalDurationHours))),
		strconv.Itoa(d.GitCommits) + " " + plural(d.GitCommits, "commit"),
	}, " · ")
	header := "# sxh Insights\n\n" + stats + "\n" + d.DateRange.Start + " to " + d.DateRange.End + "\n\n"
	u := fileURL(r.HTMLPath)
	reco := ""
	if r.Reco != nil {
		reco = "\n" + TipLine(r.Reco) + "\n"
	}
	return "The user just ran /insights to generate a usage report analyzing their sxh sessions.\n\n" +
		"Here is the full insights data:\n" + r.Insights.JSON() + "\n\n" +
		"Report URL: " + u + "\n" +
		"HTML file: " + r.HTMLPath + "\n" +
		"Facets directory: " + FacetsDir(dir) + "\n\n" +
		"At-a-glance summary (for your context only — the user has not seen any output yet):\n" +
		header + glanceSummary(r.Insights) + "\n\n" +
		"Respond with exactly the following, and nothing else. Do not add, omit, or reword any line:\n\n" +
		"Your shareable insights report is ready:\n" + u + "\n" + reco + "\n" +
		"Want to dig into any section or try one of the suggestions?"
}
