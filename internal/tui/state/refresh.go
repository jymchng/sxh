package state

// RefreshInfo merges a freshly fetched session record (session.get) into
// the mirror: name, status, metadata and update time. It is used when a
// daemon event says the session changed without carrying the new values
// (session.updated with only a status). Records of other sessions are
// ignored.
func (s *Session) RefreshInfo(info SessionInfo) Change {
	if info.ID == "" || info.ID != s.info.ID {
		return Change{}
	}
	changed := false
	if info.Name != s.info.Name {
		s.info.Name, changed = info.Name, true
	}
	if info.Status != "" && info.Status != s.info.Status {
		s.info.Status, changed = info.Status, true
	}
	if info.Metadata != nil {
		s.info.Metadata, changed = info.Metadata, true
	}
	if !info.UpdatedAt.IsZero() && info.UpdatedAt.After(s.info.UpdatedAt) {
		s.info.UpdatedAt = info.UpdatedAt
	}
	if !changed {
		return Change{}
	}
	return Change{Session: true}
}
