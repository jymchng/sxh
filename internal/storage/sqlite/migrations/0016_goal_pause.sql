-- 0016_goal_pause.sql — paused session goals (PART-D: BG-26).
--
-- A goal is paused while the evaluator found the agent blocked on the
-- user (paused_at != 0, unix nanoseconds); the next user turn resumes it.

ALTER TABLE goals ADD COLUMN paused_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE goals ADD COLUMN paused_reason TEXT NOT NULL DEFAULT '';
