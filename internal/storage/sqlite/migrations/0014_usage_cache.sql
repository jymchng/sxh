-- 0014_usage_cache.sql — what a usage record was for, and prompt-cache
-- bookkeeping (SESS-20).
--
-- purpose: '' for a call of the main conversation loop, else
-- 'compaction', 'side_query' or 'title'. effort is the effort sent with
-- the call ('' = none). cache_miss_tokens > 0 marks a call that
-- re-processed prompt tokens it could have read from the provider's
-- prompt cache, with the cause the daemon detected. cache_rebuild=1 marks
-- an expected rebuild (the call after a compaction).
ALTER TABLE usage_records ADD COLUMN purpose TEXT NOT NULL DEFAULT '';
ALTER TABLE usage_records ADD COLUMN effort TEXT NOT NULL DEFAULT '';
ALTER TABLE usage_records ADD COLUMN cache_miss_tokens INTEGER NOT NULL DEFAULT 0;
ALTER TABLE usage_records ADD COLUMN cache_miss_cause TEXT NOT NULL DEFAULT '';
ALTER TABLE usage_records ADD COLUMN cache_miss_detail TEXT NOT NULL DEFAULT '';
ALTER TABLE usage_records ADD COLUMN cache_rebuild INTEGER NOT NULL DEFAULT 0;
