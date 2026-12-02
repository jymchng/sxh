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
    created_at        INTEGER NOT NULL,
    delivered_at      INTEGER
);
CREATE INDEX idx_session_messages_to ON session_messages(to_session_id, state, created_at);
CREATE INDEX idx_session_messages_from ON session_messages(from_session_id, created_at);
CREATE UNIQUE INDEX idx_session_messages_idem
    ON session_messages(to_session_id, from_session_id, idempotency_key)
    WHERE idempotency_key <> '';
