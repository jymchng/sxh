-- 0015_message_fields.sql — inter-session messaging, second pass (PART-X:
-- MSG-01, MSG-02, MSG-12, MSG-19, MSG-20).
--
-- kind, summary and in_reply_to are what the sender said about the
-- message; delivered_round is the model-call number of the delivering
-- turn. state gains 'refused' (a refusal against a known recipient is
-- recorded, with its reason in `failure`), 'expired' (undelivered past
-- expires_at) and 'cancelled' (session.cancel_message while pending).
-- (0014 is reserved by PART-D's usage_cache migration; numbers are a set, see migrate.go.)
ALTER TABLE session_messages ADD COLUMN kind TEXT NOT NULL DEFAULT 'text';        -- text|task|notice|protocol
ALTER TABLE session_messages ADD COLUMN summary TEXT NOT NULL DEFAULT '';
ALTER TABLE session_messages ADD COLUMN in_reply_to TEXT NOT NULL DEFAULT '';     -- message id being answered
ALTER TABLE session_messages ADD COLUMN delivered_round INTEGER NOT NULL DEFAULT 0;
ALTER TABLE session_messages ADD COLUMN expires_at INTEGER;                       -- NULL: never expires
-- 1: the sender asked for one idle notice; 2: the notice was sent.
ALTER TABLE session_messages ADD COLUMN notify_when_idle INTEGER NOT NULL DEFAULT 0;
CREATE INDEX idx_session_messages_pair ON session_messages(from_session_id, to_session_id, created_at);
