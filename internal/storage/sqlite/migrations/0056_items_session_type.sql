-- 0056_items_session_type.sql — conversation items by session and type
-- (PERF-DMN-06): the latest compaction of a session, its restored-files
-- notice and session.snapshot look items up by type; with only
-- (session_id, seq) such a lookup walked every item of the session.
CREATE INDEX IF NOT EXISTS idx_items_session_type_seq ON conversation_items(session_id, type, seq);

-- The newest events of a type (session.context's last real input, the
-- latest usage): with only (session_id, type) the lookup read and sorted
-- every event of that type of the session.
CREATE INDEX IF NOT EXISTS idx_events_session_type_seq ON events(session_id, type, sequence);
