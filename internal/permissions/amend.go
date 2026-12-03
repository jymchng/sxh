package permissions

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/sxh-io/sxh/internal/domain/permission"
)

// amended is an approval's amended input (PERM-05), validated and
// re-checked; the zero value is "not amended".
type amended struct {
	input    json.RawMessage
	resource string
	summary  string
	risk     Risk
	reason   string
}

// applied is what the approval's "applied" object records about the
// amendment (the original input stays on the approval itself).
func (a amended) applied() map[string]any {
	if a.input == nil {
		return nil
	}
	return map[string]any{
		"amended_input":    a.input,
		"amended_resource": a.resource,
		"amended_summary":  a.summary,
		"amended_risk":     string(a.risk),
	}
}

// amendment validates o.Input for the approval: an approval once, of a
// request whose execution waits in this daemon (it rebuilds the request:
// schema check, resource, summary), and that the policy does not deny.
// An input equal to the original is no amendment.
func (s *Service) amendment(ctx context.Context, approvalID, scope string, o DecideOptions) (amended, error) {
	if len(o.Input) == 0 || string(o.Input) == "null" {
		return amended{}, nil
	}
	if !o.Approved {
		return amended{}, fmt.Errorf("%w: an amended input applies to approvals only", ErrInvalidDecision)
	}
	if scope != ScopeOnce || o.Rule != nil {
		return amended{}, fmt.Errorf("%w: an amended input is approved once (no scope or rule)", ErrInvalidDecision)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, o.Input); err != nil {
		return amended{}, fmt.Errorf("%w: the amended input is not valid JSON", ErrInvalidDecision)
	}
	s.mu.Lock()
	rebuild := s.amenders[approvalID]
	s.mu.Unlock()
	if rebuild == nil {
		p, err := s.Get(ctx, approvalID)
		switch {
		case err != nil:
			return amended{}, ErrUnknownApproval
		case p.State != permission.Pending:
			return amended{}, fmt.Errorf("%w: approval is %s", ErrAlreadyResolved, p.State)
		}
		return amended{}, fmt.Errorf("%w: this request cannot be amended", ErrInvalidDecision)
	}
	req, err := rebuild(json.RawMessage(compact.Bytes()))
	if err != nil {
		return amended{}, fmt.Errorf("%w: %v", ErrInvalidDecision, err)
	}
	if orig, err := s.Get(ctx, approvalID); err == nil && len(orig.Input) > 0 {
		var o2 bytes.Buffer
		if json.Compact(&o2, orig.Input) == nil && bytes.Equal(o2.Bytes(), compact.Bytes()) {
			return amended{}, nil
		}
	}
	_, v, err := s.evaluate(ctx, req)
	if err != nil {
		return amended{}, err
	}
	if v.Effect == Deny {
		return amended{}, fmt.Errorf("%w: the amended input is denied by policy: %s", ErrInvalidDecision, v.Reason)
	}
	return amended{input: req.Input, resource: req.Resource, summary: req.Summary, risk: v.Risk, reason: v.Reason}, nil
}
