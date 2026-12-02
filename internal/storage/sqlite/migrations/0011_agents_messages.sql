-- 0011_agents_messages.sql — inter-session messaging (BE-E2, D16).
--
-- One row per message accepted by session.send_message / the send_message
-- tool. The row is the queue: undelivered messages of a session are its
-- rows with state='pending'. Delivery (state -> delivered, with the
-- inbound_message conversation item) happens in one transaction at the
-- recipient's next tool-round boundary or turn start.
CREATE TABLE session_messages (
    id                TEXT PRIMARY KEY,
    from_session_id   TEXT NOT NULL DEFAULT '',      -- '' = relayed by a client without a sender session
    from_label        TEXT NOT NULL DEFAULT '',      -- sender's display label at send time (untrusted text)
    to_session_id     TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    relation          TEXT NOT NULL DEFAULT 'peer',  -- sender seen from the recipient: parent|child|tree|peer|client
    body              TEXT NOT NULL,
    state             TEXT NOT NULL DEFAULT 'pending', -- pending|delivered|failed
    wake              INTEGER NOT NULL DEFAULT 0,    -- 1: may start a turn on an idle recipient
    idempotency_key   TEXT NOT NULL DEFAULT '',
    failure           TEXT NOT NULL DEFAULT '',      -- reason when state='failed'
    delivered_turn_id TEXT NOT NULL DEFAULT '',
    item_id           TEXT NOT NULL DEFAULT '',      -- the inbound_message conversation item
    outcome           TEXT NOT NULL DEFAULT '',      -- queued|started_turn|resumed (what the sender was told)
    outcome_turn_id   TEXT NOT NULL DEFAULT '',      -- the turn a wake started, if any
    hops              INTEGER NOT NULL DEFAULT 0,    -- agent-to-agent hops since the last client input (loop guard)
    created_at        INTEGER NOT NULL,
    delivered_at      INTEGER
);
CREATE INDEX idx_session_messages_to ON session_messages(to_session_id, state, created_at);
CREATE INDEX idx_session_messages_from ON session_messages(from_session_id, created_at);
CREATE UNIQUE INDEX idx_session_messages_idem
    ON session_messages(to_session_id, from_session_id, idempotency_key)
    WHERE idempotency_key <> '';

-- Subagent runs (BE-E2, D15): one row per child session created by the
-- `task` tool. It is the durable link between a parent tool call and its
-- child, and what recovery reads to report children whose run was cut by
-- a restart. A child resumed by a later message keeps its row (runs is
-- incremented, status goes back to 'running').
CREATE TABLE subagent_runs (
    child_session_id  TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
    parent_session_id TEXT NOT NULL,
    parent_turn_id    TEXT NOT NULL DEFAULT '',
    parent_call_id    TEXT NOT NULL DEFAULT '',
    child_turn_id     TEXT NOT NULL DEFAULT '',      -- the turn of the current/last run
    description       TEXT NOT NULL DEFAULT '',
    subagent_type     TEXT NOT NULL DEFAULT '',
    model             TEXT NOT NULL DEFAULT '',
    background        INTEGER NOT NULL DEFAULT 0,
    status            TEXT NOT NULL DEFAULT 'running', -- running|completed|failed|cancelled|interrupted
    result_preview    TEXT NOT NULL DEFAULT '',
    error             TEXT NOT NULL DEFAULT '',
    stopped_by        TEXT NOT NULL DEFAULT '',      -- 'client' when a human client stopped it (agent.cancel / turn.cancel)
    runs              INTEGER NOT NULL DEFAULT 1,
    started_at        INTEGER NOT NULL,
    completed_at      INTEGER
);
CREATE INDEX idx_subagent_runs_parent ON subagent_runs(parent_session_id, started_at);
CREATE INDEX idx_subagent_runs_status ON subagent_runs(status);

-- A deleted parent takes its run rows along (the child sessions and
-- their own rows stay; child rows cascade with the child session).
CREATE TRIGGER trg_subagent_runs_parent_delete AFTER DELETE ON sessions
BEGIN
    DELETE FROM subagent_runs WHERE parent_session_id = OLD.id;
END;
