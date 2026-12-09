-- Home store: what was written to a session's transcript file beside its
-- conversation rows (internal/homestore/facts.go), as one JSON object:
-- the event sequence the fact rows were written up to, the last row of
-- the parent chain, the queued prompts, the tools named by tools-used,
-- the titles and the cost figures last written.
ALTER TABLE home_transcripts ADD COLUMN facts TEXT NOT NULL DEFAULT '{}';
