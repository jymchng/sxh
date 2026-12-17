package extmodule

import (
	"context"
	"sync"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/codereview"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// MetaReviewSecondLook marks the input of a forked /code-review's
// second look.
const MetaReviewSecondLook = "code_review_second_look"

// reviewLook is a forked /code-review that takes a second look for
// missed bugs and filters its findings (Claude Code 2.1.349,
// codereview.Review).
type reviewLook struct {
	review codereview.Review
	first  string
	asked  bool // the second look was sent
}

// reviewLooks holds the forked reviews by their child session, or by
// parent and name until the child is known.
type reviewLooks struct {
	mu     sync.Mutex
	byName map[string]*reviewLook
	child  map[string]*reviewLook
	// allHidden are the children whose filter hid every finding.
	allHidden map[string]bool
}

func lookKey(parent, name string) string { return parent + "\x00" + name }

// expectReview registers the review that the subagent name of parent
// is about to run.
func (m *Module) expectReview(parent, name string, r codereview.Review) {
	m.looks.mu.Lock()
	defer m.looks.mu.Unlock()
	if m.looks.byName == nil {
		m.looks.byName, m.looks.child, m.looks.allHidden = map[string]*reviewLook{}, map[string]*reviewLook{}, map[string]bool{}
	}
	m.looks.byName[lookKey(parent, name)] = &reviewLook{review: r}
}

// dropExpectedReview forgets a review whose subagent did not start.
func (m *Module) dropExpectedReview(parent, name string) {
	m.looks.mu.Lock()
	defer m.looks.mu.Unlock()
	delete(m.looks.byName, lookKey(parent, name))
}

// reviewOf is the review of child sess (bound on first sight).
func (m *Module) reviewOf(sess *session.Session) *reviewLook {
	m.looks.mu.Lock()
	defer m.looks.mu.Unlock()
	if l := m.looks.child[sess.ID]; l != nil {
		return l
	}
	k := lookKey(sess.ParentSessionID, sess.Name)
	l := m.looks.byName[k]
	if l != nil {
		delete(m.looks.byName, k)
		m.looks.child[sess.ID] = l
	}
	return l
}

// rewrite is the report rewrite of child's review.
func (m *Module) rewrite(childID string, r codereview.Review, first string) func(string) string {
	return func(final string) string {
		out, all := r.Result(first, final)
		m.looks.mu.Lock()
		if all {
			m.looks.allHidden[childID] = true
		} else {
			delete(m.looks.allHidden, childID)
		}
		m.looks.mu.Unlock()
		return out
	}
}

// takeAllHidden reports (once) a review whose filter hid every finding.
func (m *Module) takeAllHidden(childID string) bool {
	m.looks.mu.Lock()
	defer m.looks.mu.Unlock()
	all := m.looks.allHidden[childID]
	delete(m.looks.allHidden, childID)
	return all
}

func (m *Module) forgetReview(childID string) {
	m.looks.mu.Lock()
	defer m.looks.mu.Unlock()
	delete(m.looks.child, childID)
}

// reviewSecondLook handles the end of a forked review's turn: after the
// first list it sends the second look, and the review's report is
// filtered; it reports whether the run goes on.
func (m *Module) reviewSecondLook(ctx context.Context, end agent.TurnEnd) bool {
	if m.app.Agents() == nil {
		return false
	}
	sess, err := m.app.SessionGet(ctx, end.SessionID)
	if err != nil || sess.Kind != session.KindSubagent {
		return false
	}
	l := m.reviewOf(sess)
	if l == nil {
		return false
	}
	if l.asked || end.Err != nil || !l.review.HasList(end.FinalText) {
		// The review ends here: its report is filtered (a first reply
		// without a list is left as it is).
		m.forgetReview(end.SessionID)
		if end.Err == nil && (l.asked || l.review.HasList(end.FinalText)) {
			m.app.Agents().SetReportRewrite(end.SessionID, m.rewrite(end.SessionID, l.review, l.first))
		}
		return false
	}
	l.first, l.asked = end.FinalText, true
	m.app.Agents().SetReportRewrite(end.SessionID, m.rewrite(end.SessionID, l.review, l.first))
	if err := m.app.Agents().ContinueRun(ctx, end.SessionID, end.TurnID, l.review.SecondLook,
		map[string]string{MetaReviewSecondLook: "1"}); err != nil {
		m.app.Logger().Warn("extensions: /code-review second look", "session", end.SessionID, "err", err)
		m.forgetReview(end.SessionID)
		return false
	}
	return true
}

// withReviewDescription gives the bundled /code-review its listing
// description: Claude Code 2.1.348 adds the filter sentence in terminal
// sessions on Fable and Opus 5.5+ (W-10; the -p listing has none).
func (m *Module) withReviewDescription(ctx context.Context, info agent.TurnInfo, skills []extensions.Skill) []extensions.Skill {
	for i, sk := range skills {
		if sk.Name != codereview.Name || !isBundled(sk) {
			continue
		}
		terminal := false
		if sess, err := m.app.SessionGet(ctx, info.SessionID); err == nil {
			terminal = sess.Config[application.ConfigEntrypoint] != application.EntrypointHeadless
		}
		d := codereview.ListingDescription(info.Model, terminal)
		if d == sk.Description {
			return skills
		}
		out := append([]extensions.Skill(nil), skills...)
		out[i].Description = d
		return out
	}
	return skills
}
