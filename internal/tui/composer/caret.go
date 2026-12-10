package composer

// CaretRow reports the caret's visual row and the draft's number of
// visual rows when laid out at width w, as View lays it out (soft-wrapped
// after the prompt gutter). An empty draft is one row with the caret on
// it. Hosts that put list navigation on Up/Down (the agent hub) use it to
// leave the keys to the editor inside a multi-row draft.
func (m *Model) CaretRow(w int) (row, rows int) {
	if len(m.buf) == 0 || w < 1 {
		return 0, 1
	}
	_, avail := m.gutter(w)
	rs, vts := m.layout(avail)
	row, _ = caretRow(m.buf, rs, m.cur, avail, vts)
	return row, len(rs)
}
