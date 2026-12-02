-- 0007_inputs.sql — steering inputs (turn.steer, BE-B). Rows go with
-- their session (session.delete).
--
-- A row is an input a controller sent to a RUNNING turn. The agent loop
-- drains unconsumed rows between iterations (after every tool result of
-- the iteration is stored) and records what became of each one.
CREATE TABLE pending_inputs (
    id          TEXT PRIMARY KEY,
    session_id  TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    turn_id     TEXT NOT NULL,
    text        TEXT NOT NULL,
    created_by  TEXT NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    consumed_at INTEGER,
    outcome     TEXT NOT NULL DEFAULT '',   -- '' pending | steered | queued | discarded
    item_id     TEXT NOT NULL DEFAULT '',   -- user_message item (outcome=steered)
    queued_turn TEXT NOT NULL DEFAULT ''    -- turn created from leftovers (outcome=queued)
);
CREATE INDEX idx_pending_inputs_turn ON pending_inputs(turn_id, consumed_at);
CREATE INDEX idx_pending_inputs_session ON pending_inputs(session_id, consumed_at);
