-- PERF-DMN-16: delivered outbox rows are removed when they are marked
-- delivered (they were never read again and grew without bound). Every
-- event has one outbox row, so the delivered count of the outbox
-- statistics (runtime.status) is the events without one.
DELETE FROM outbox WHERE status='delivered';
