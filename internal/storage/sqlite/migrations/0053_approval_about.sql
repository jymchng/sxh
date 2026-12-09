-- 0053_approval_about.sql — what the permission prompt says about a tool
-- that is not sxh's own (an MCP tool: its display name and the server's
-- description), as a JSON object; empty for the other tools.
ALTER TABLE approval_details ADD COLUMN about TEXT NOT NULL DEFAULT '';
