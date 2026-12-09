-- 0046_usage_attribution.sql — what each model call is attributed to
-- (SESS-25, Claude Code's "What's contributing to your usage?"): the
-- child agent type that made it, the skill, plugin and MCP server whose
-- work it continued, the schedule that started its turn, its effort and
-- the context the request carried. All columns default to empty or zero,
-- so records written before this migration count as unattributed.
ALTER TABLE usage_records ADD COLUMN agent_type TEXT NOT NULL DEFAULT '';
ALTER TABLE usage_records ADD COLUMN skill TEXT NOT NULL DEFAULT '';
ALTER TABLE usage_records ADD COLUMN plugin TEXT NOT NULL DEFAULT '';
ALTER TABLE usage_records ADD COLUMN mcp_server TEXT NOT NULL DEFAULT '';
ALTER TABLE usage_records ADD COLUMN schedule_id TEXT NOT NULL DEFAULT '';
ALTER TABLE usage_records ADD COLUMN effort TEXT NOT NULL DEFAULT '';
ALTER TABLE usage_records ADD COLUMN subagent INTEGER NOT NULL DEFAULT 0;
ALTER TABLE usage_records ADD COLUMN workflow INTEGER NOT NULL DEFAULT 0;
ALTER TABLE usage_records ADD COLUMN always_on_tokens INTEGER NOT NULL DEFAULT 0;
ALTER TABLE usage_records ADD COLUMN large_tool_result_tokens INTEGER NOT NULL DEFAULT 0;
