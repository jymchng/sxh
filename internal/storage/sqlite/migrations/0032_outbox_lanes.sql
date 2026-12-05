-- Per-session outbox lanes: the dispatcher reads one session's pending
-- entries in sequence order (events(session_id, sequence) joined to the
-- outbox row of each event) and marks entries by event ID.
CREATE INDEX IF NOT EXISTS idx_outbox_event ON outbox(event_id);
CREATE INDEX IF NOT EXISTS idx_outbox_session_status ON outbox(session_id, status);
