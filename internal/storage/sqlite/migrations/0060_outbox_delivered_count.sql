-- PERF-DMN-16: delivered outbox rows are removed when they are marked
-- delivered; how many each session had is counted here, so the outbox
-- statistics (runtime.status) read as before. A deleted session's count
-- goes with it, as its rows did.
CREATE TABLE IF NOT EXISTS outbox_delivered (
    session_id TEXT PRIMARY KEY,
    n          INTEGER NOT NULL DEFAULT 0
);
INSERT INTO outbox_delivered (session_id, n)
    SELECT session_id, COUNT(*) FROM outbox WHERE status='delivered' GROUP BY session_id;
DELETE FROM outbox WHERE status='delivered';
CREATE TRIGGER IF NOT EXISTS outbox_delivered_session_deleted AFTER DELETE ON sessions
BEGIN
    DELETE FROM outbox_delivered WHERE session_id = OLD.id;
END;
