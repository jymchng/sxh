package state

import (
	"maps"
	"slices"
)

// Snapshot is the mirror as the snapshot another mirror starts from
// (linear mode's commands). It shares nothing that either mirror
// changes: the two are used from different goroutines, and a map they
// both held would crash the program.
func (s *Session) Snapshot() Snapshot {
	info := s.info
	info.Config, info.Metadata = maps.Clone(info.Config), maps.Clone(info.Metadata)
	snap := Snapshot{Session: info, Cursor: s.Cursor(), HasMore: s.HasOlder(), FirstSeq: s.OlderBefore()}
	for _, it := range s.Items() {
		c := *it
		c.dec = nil // decoded again by the other mirror
		snap.Items = append(snap.Items, c)
	}
	for _, t := range s.Turns() {
		c := *t
		c.Metadata = maps.Clone(c.Metadata)
		snap.Turns = append(snap.Turns, c)
	}
	for _, a := range s.PendingApprovals() {
		c := *a
		c.Scopes = slices.Clone(c.Scopes)
		snap.Approvals = append(snap.Approvals, c)
	}
	for _, w := range s.Workers() {
		c := *w
		c.Metadata = maps.Clone(c.Metadata)
		snap.Workers = append(snap.Workers, c)
	}
	return snap
}
