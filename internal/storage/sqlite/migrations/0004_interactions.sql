-- 0004_interactions.sql — questions to the user and plan approvals
-- (BE-A, backend-audit D3).
--
-- An interaction is a durable request from the model to the humans
-- attached to a session: a question (ask_user_question) or a plan waiting
-- for approval (exit_plan_mode). It is answered once, by an authorised
-- client, through interaction.answer; nothing else resolves it except
-- cancellation (turn cancel, daemon restart, interaction.cancel) and the
-- optional timeout.
CREATE TABLE interactions (
    id              TEXT PRIMARY KEY,
    session_id      TEXT NOT NULL,
    turn_id         TEXT NOT NULL DEFAULT '',
    call_id         TEXT NOT NULL DEFAULT '',
    kind            TEXT NOT NULL CHECK (kind IN ('question', 'plan')),
    payload         TEXT NOT NULL DEFAULT '{}',
    state           TEXT NOT NULL CHECK (state IN ('PENDING', 'ANSWERED', 'CANCELLED', 'EXPIRED')),
    answer          TEXT NOT NULL DEFAULT '',
    answered_by     TEXT NOT NULL DEFAULT '',
    note            TEXT NOT NULL DEFAULT '',
    item_id         TEXT NOT NULL DEFAULT '',
    idempotency_key TEXT NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL,
    resolved_at     INTEGER,
    expires_at      INTEGER
);
CREATE INDEX idx_interactions_session ON interactions(session_id, created_at);
CREATE INDEX idx_interactions_state ON interactions(state);

-- Interactions go with their session on session.delete. (The session's
-- plan file under <data_dir>/plans is not removed: there is no
-- session-delete hook yet.)
CREATE TRIGGER trg_interactions_session_delete AFTER DELETE ON sessions
BEGIN
    DELETE FROM interactions WHERE session_id = OLD.id;
END;
