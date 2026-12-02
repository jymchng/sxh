-- 0002_approval_context_lineage.sql — Phase 0 shared schema.
--
-- Approval context (B9): the tool input, the model's call id and a human
-- summary (for execute_shell: the command) so clients can render what an
-- approval is about.
ALTER TABLE approvals ADD COLUMN input   TEXT NOT NULL DEFAULT '{}';
ALTER TABLE approvals ADD COLUMN call_id TEXT NOT NULL DEFAULT '';
ALTER TABLE approvals ADD COLUMN summary TEXT NOT NULL DEFAULT '';

-- Session lineage shared by fork (W-F) and subagent (W-H) work. Only the
-- schema and plumbing land here; no fork/subagent behaviour.
ALTER TABLE sessions ADD COLUMN kind                TEXT NOT NULL DEFAULT 'primary'; -- primary|fork|subagent
ALTER TABLE sessions ADD COLUMN parent_session_id   TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN parent_turn_id      TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN parent_call_id      TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN forked_from_turn_id TEXT NOT NULL DEFAULT '';
CREATE INDEX idx_sessions_parent ON sessions(parent_session_id);
CREATE INDEX idx_sessions_workspace ON sessions(workspace_path);

-- Queue core: QUEUED turns are dequeued oldest-first per session.
CREATE INDEX idx_turns_session_status ON turns(session_id, status, created_at);
