-- 0003_permissions.sql — permission grants and approval prompt details
-- (BE-A, backend-audit D2).

-- A grant is a durable rule created by an approver: either with an
-- approval ("don't ask again", scope session or workspace) or directly
-- through permission.rules.add. Session grants apply to one session;
-- workspace grants apply to every session whose workspace_path equals the
-- grant's.
CREATE TABLE permission_grants (
    id                 TEXT PRIMARY KEY,
    scope              TEXT NOT NULL CHECK (scope IN ('session', 'workspace')),
    session_id         TEXT NOT NULL DEFAULT '',
    workspace_path     TEXT NOT NULL DEFAULT '',
    tool_pattern       TEXT NOT NULL,
    resource_pattern   TEXT NOT NULL DEFAULT '',
    effect             TEXT NOT NULL CHECK (effect IN ('allow', 'ask', 'deny')),
    created_by         TEXT NOT NULL DEFAULT '',
    source_approval_id TEXT NOT NULL DEFAULT '',
    created_at         INTEGER NOT NULL,
    expires_at         INTEGER
);
CREATE INDEX idx_grants_session ON permission_grants(scope, session_id);
CREATE INDEX idx_grants_workspace ON permission_grants(scope, workspace_path);

-- What an approval prompt shows beyond the approval row itself: the human
-- title ("Bash command", "Edit file", "Create file"), the risk grade, the
-- reason the request asks, the tool's effects and the grant options the
-- daemon offers. One row per approval, written in the approval's
-- transaction.
CREATE TABLE approval_details (
    approval_id   TEXT PRIMARY KEY,
    title         TEXT NOT NULL DEFAULT '',
    risk          TEXT NOT NULL DEFAULT '',
    reason        TEXT NOT NULL DEFAULT '',
    effects       TEXT NOT NULL DEFAULT '[]',
    grant_options TEXT NOT NULL DEFAULT '[]',
    applied       TEXT NOT NULL DEFAULT '{}'
);

-- Rows go with their owner on session.delete: session grants with their
-- session (workspace grants outlive sessions), prompt details with their
-- approval.
CREATE TRIGGER trg_permission_grants_session_delete AFTER DELETE ON sessions
BEGIN
    DELETE FROM permission_grants WHERE scope = 'session' AND session_id = OLD.id;
END;
CREATE TRIGGER trg_approval_details_approval_delete AFTER DELETE ON approvals
BEGIN
    DELETE FROM approval_details WHERE approval_id = OLD.id;
END;
