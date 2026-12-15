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

// SkillWatchRoots lists the folders watched for a workspace (tests).
func (m *Module) SkillWatchRoots(workspace string) (roots []string, present map[string]bool) {
	m.mu.Lock()
	w := m.skillW
	m.mu.Unlock()
	if w == nil {
		return nil, nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	ws := w.wss[workspace]
	if ws == nil {
		return nil, nil
	}
	present = map[string]bool{}
	for r, ok := range ws.present {
		present[r] = ok
	}
	return append([]string(nil), ws.roots...), present
}
