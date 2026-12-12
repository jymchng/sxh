-- 0054_run_started_foreground.sql — whether a subagent run started in the
-- foreground (a tool call waited for it). The flag stays when the run is
-- moved to the background later: Claude Code's startedInForeground, which
-- keeps a SendMessage from moving such a subagent's running command. A
-- resumed run starts in the background. Runs recorded before this
-- migration count as started in the foreground while they are in it.
ALTER TABLE subagent_runs ADD COLUMN started_foreground INTEGER NOT NULL DEFAULT 0;
UPDATE subagent_runs SET started_foreground = 1 WHERE background = 0;
