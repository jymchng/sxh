package extmodule

// SkillWatchState reports whether the skill folder watcher runs and how
// many workspaces it follows (tests).
func (m *Module) SkillWatchState() (running bool, workspaces int) {
	m.mu.Lock()
	w := m.skillW
	m.mu.Unlock()
	if w == nil {
		return false, 0
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.running, len(w.wss)
}
