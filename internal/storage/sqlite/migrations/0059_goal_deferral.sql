-- 0059_goal_deferral.sql: what a goal must keep across a daemon restart
-- (OWN-120).
--
-- deferral is the goal's deferral and check-in state as JSON
-- (goals.DeferralState: the run's start, its check-ins, the last pass,
-- the idle check-ins since the user's last message); '' when the goal
-- has none. Before, it lived in memory and a restart forgot it: the
-- idle check-in of a goal waiting on background work never came.
--
-- paused_by is who paused the goal ('model' for the PauseGoal tool).
-- Before, it was not stored, so a goal the model paused was read back
-- as one the evaluator paused.
ALTER TABLE goals ADD COLUMN deferral TEXT NOT NULL DEFAULT '';
ALTER TABLE goals ADD COLUMN paused_by TEXT NOT NULL DEFAULT '';
