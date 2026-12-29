package application

import (
	"context"
	"math"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// NoticeBudget is the kind of the spending-limit line.
const NoticeBudget = "usd_budget"

// BudgetLine is Claude Code 2.1.358's line for a session with
// --max-budget-usd (live, parity runs oddcli/budget-tiny and
// oddcli2/budget-big): in the first message's reminders, before the
// date, "USD budget: $0/$5; $5 remaining", and again in a system message
// after a tool round when the figure has changed ("USD budget:
// $0.0006000000000000001/$5; $4.9994 remaining"). The amounts are
// written as JavaScript writes numbers.
func BudgetLine(spent, limit float64) string {
	return "USD budget: $" + jsFloat(spent) + "/$" + jsFloat(limit) + "; $" + jsFloat(math.Max(limit-spent, 0)) + " remaining"
}

// jsFloat writes f as JavaScript's Number.prototype.toString does:
// the shortest digits that read back as f, in plain notation from 1e-6
// up to 1e21 ("0.000001", "1e-7").
func jsFloat(f float64) string {
	if a := math.Abs(f); a != 0 && (a < 1e-6 || a >= 1e21) {
		s := strconv.FormatFloat(f, 'e', -1, 64)
		mant, exp, _ := strings.Cut(s, "e")
		sign := exp[:1]
		exp = strings.TrimLeft(exp[1:], "0")
		if sign == "-" {
			return mant + "e-" + exp
		}
		return mant + "e+" + exp
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// budgetNotice tells the main conversation of a session tree with a
// spending limit what it has spent, when the figure changes. sxh ships
// no prices (docs/differences-from-cc.md, "--max-budget-usd needs a
// configured price"): a model without a configured price counts as $0,
// so the line would promise a limit that is not kept, and is left out.
func (m *AgentsModule) budgetNotice(ctx context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	root, spent, limit, _ := m.budgetOf(ctx, info.SessionID)
	if root == nil || limit == "" || root.ID != info.SessionID || !m.s.modelPriced(ctx, info.ProviderName, info.Model) {
		return "", announced, nil
	}
	max, err := strconv.ParseFloat(limit, 64)
	if err != nil {
		return "", announced, nil
	}
	line := BudgetLine(spent, max)
	if line == announced {
		return "", announced, nil
	}
	return line, line, nil
}

// modelPriced reports a model with a configured price.
func (s *Services) modelPriced(ctx context.Context, provider, model string) bool {
	cp, ok := s.Module("usage").(catalogProvider)
	if !ok || cp.Catalog() == nil {
		return false
	}
	info, known, _ := cp.Catalog().Resolve(ctx, provider, model)
	return known && info.Priced()
}
