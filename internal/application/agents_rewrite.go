package application

// SetReportRewrite makes f turn the completed report of the subagent
// childID before its parent reads it (the task notification or the
// foreground result): /code-review's filter of a forked review's
// findings (Claude Code 2.1.349, internal/codereview/secondlook.go).
func (m *AgentsModule) SetReportRewrite(childID string, f func(string) string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rewrites[childID] = f
}

// rewriteReport applies childID's rewrite to text; done forgets it.
func (m *AgentsModule) rewriteReport(childID, text string, done bool) string {
	m.mu.Lock()
	f := m.rewrites[childID]
	if done {
		delete(m.rewrites, childID)
	}
	m.mu.Unlock()
	if f == nil {
		return text
	}
	return f(text)
}
