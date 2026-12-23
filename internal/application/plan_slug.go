package application

// Plan file names, as Claude Code 2.1.337 names them (getPlanSlug): a
// session's plan file is <plans dir>/<slug>.md, the slug chosen the first
// time the session plans and kept with the session (metadata plan_slug).
// Seeded with the prompt of the turn that planned, the slug is its first
// four words in kebab case (at most 40 characters) then a random
// adjective-noun ("fix-the-login-page-gentle-brook"); without a usable
// prompt it is three random words, adjective-verb-noun
// ("calm-brewing-comet"). A name a file already has is drawn again (ten
// tries). A subagent's plan file is <root slug>-agent-<session id>.md. A
// session whose plan file predates the slugs keeps <session id>.md.

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
)

// MetaPlanSlug is the session metadata key of the plan file's slug.
const MetaPlanSlug = "plan_slug"

// planSlugTries is Claude Code's Xc: the draws before a taken name is kept.
const planSlugTries = 10

// pastedMarker is Claude Code's $H: the placeholders of pasted text and
// images in a prompt.
var pastedMarker = regexp.MustCompile(`\[(?:Pasted text #\d+(?: \+\d+ lines)?|✦ Team setup guide #\d+(?: \+\d+ lines)?|Image #\d+|\.\.\.Truncated text #\d+ \+\d+ lines\.\.\.)\]`)

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

// PlanSlugWords is Claude Code's IPi: the first four words of a prompt,
// lower-cased, in kebab case, at most 40 characters.
func PlanSlugWords(prompt string) string {
	words := strings.Fields(pastedMarker.ReplaceAllString(prompt, " "))
	if len(words) > 4 {
		words = words[:4]
	}
	s := nonSlug.ReplaceAllString(strings.ToLower(strings.Join(words, " ")), "-")
	if len(s) > 40 {
		s = s[:40]
	}
	return strings.Trim(s, "-")
}

func pick(words []string) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return words[binary.BigEndian.Uint32(b[:])%uint32(len(words))]
}

// NewPlanSlug draws a slug (Claude Code's getPlanSlug draw).
func NewPlanSlug(seed string) string {
	if w := PlanSlugWords(seed); w != "" {
		return w + "-" + pick(planAdjectives) + "-" + pick(planNouns)
	}
	return pick(planAdjectives) + "-" + pick(planVerbs) + "-" + pick(planNouns)
}

// PlanFileName is the base name (without .md) of a session's plan file
// in dir, the plans directory; seed is the prompt of the turn that plans
// ("": the session's latest prompt). The slug is drawn and stored the
// first time.
func (s *Services) PlanFileName(ctx context.Context, sessionID, dir, seed string) string {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return sessionID
	}
	if sess.ParentSessionID != "" {
		root := sess
		for i := 0; i < 16 && root.ParentSessionID != ""; i++ {
			p, err := s.SessionGet(ctx, root.ParentSessionID)
			if err != nil {
				break
			}
			root = p
		}
		if root.ParentSessionID == "" {
			if slug := s.planSlugOf(ctx, root, dir, "", s.inPlanMode(sess)); slug != "" {
				return slug + "-agent-" + sessionID
			}
		}
		return sessionID
	}
	return s.planSlugOf(ctx, sess, dir, seed, false)
}

// planSlugOf returns (drawing and storing it if need be) the plan slug
// of a top-level session; childPlans: for a subagent that plans, whatever
// the session itself does.
func (s *Services) planSlugOf(ctx context.Context, sess *session.Session, dir, seed string, childPlans bool) string {
	s.planSlugMu.Lock()
	defer s.planSlugMu.Unlock()
	if v := sess.Metadata[MetaPlanSlug]; v != "" {
		return v
	}
	if v, ok := s.planSlugs[sess.ID]; ok {
		return v
	}
	slug := ""
	if _, err := os.Stat(filepath.Join(dir, sess.ID+".md")); err == nil {
		slug = sess.ID // a plan file from before the slugs
	} else {
		if !childPlans && !s.inPlanMode(sess) {
			return "" // named after the prompt that plans, not the first one (2.1.354, live, zbq)
		}
		if seed == "" {
			var asked bool
			seed, asked = s.latestPrompt(ctx, sess.ID, childPlans)
			if !asked {
				// No prompt yet (a client asking for the plan file of a
				// session started in plan mode): Claude Code draws the
				// slug with the first prompt that plans, so nothing is
				// drawn or kept before it.
				return ""
			}
		}
		for i := 0; i < planSlugTries; i++ {
			slug = NewPlanSlug(seed)
			if _, err := os.Stat(filepath.Join(dir, slug+".md")); err != nil {
				break
			}
		}
	}
	if s.planSlugs == nil {
		s.planSlugs = map[string]string{}
	}
	s.planSlugs[sess.ID] = slug
	// Stored by the session's actor, which may be running this turn.
	go func(ctx context.Context, id string) {
		if _, err := s.askActor(ctx, id, msgUpdateSession{Merge: map[string]string{MetaPlanSlug: slug}}); err != nil {
			s.log.Debug("plan slug not stored", "session", id, "error", err.Error())
		}
	}(context.WithoutCancel(ctx), sess.ID)
	return slug
}

// latestPrompt is the input of the user turn that runs: the prompt that
// is planning (Claude Code's planSlugSeed); ok is false when no turn
// runs. With ended, the latest user turn's, running or not.
func (s *Services) latestPrompt(ctx context.Context, sessionID string, ended bool) (prompt string, ok bool) {
	turns, err := s.TurnList(ctx, sessionID, 8)
	if err != nil {
		return "", false
	}
	running := ended // turns still queued come first
	for _, t := range turns {
		running = running || t.Status != turn.Pending && t.Status != turn.Queued && !turnEnded(t.Status)
		if !running {
			if turnEnded(t.Status) {
				return "", false // no prompt is being answered
			}
			continue
		}
		if src := t.Metadata["source"]; src == "" || src == SourceUser {
			return t.Input, true
		}
	}
	return "", false
}
