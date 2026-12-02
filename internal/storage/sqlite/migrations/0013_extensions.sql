-- 0013_extensions.sql — extension state (BE-D2: MCP approvals, plugins).
--
-- Per-workspace decisions about project-declared MCP servers
-- (<workspace>/.mcp.json). A row exists only once a human decided; a
-- server without a row (or whose definition fingerprint changed since
-- the decision) is pending and is not started. server_name '*' is the
-- "this and all future servers of this project" decision.
CREATE TABLE mcp_approvals (
    workspace_path TEXT    NOT NULL,
    server_name    TEXT    NOT NULL,
    fingerprint    TEXT    NOT NULL DEFAULT '',
    approved       INTEGER NOT NULL,
    decided_by     TEXT    NOT NULL DEFAULT '',
    decided_at     INTEGER NOT NULL,
    PRIMARY KEY (workspace_path, server_name)
);

-- MCP servers switched off by a user. scope_key is the workspace path
-- (the switch is per workspace for every scope of server).
CREATE TABLE mcp_server_states (
    scope_key   TEXT    NOT NULL,
    server_name TEXT    NOT NULL,
    disabled    INTEGER NOT NULL,
    updated_by  TEXT    NOT NULL DEFAULT '',
    updated_at  INTEGER NOT NULL,
    PRIMARY KEY (scope_key, server_name)
);

-- Plugin enablement. scope_key is 'user' for plugins of the user config
-- directory, or the workspace path for project plugins. A plugin without
-- a row is disabled. digest is the content digest that was reviewed when
-- the plugin was enabled; a plugin whose content changed is not loaded
-- until it is enabled again.
CREATE TABLE plugin_states (
    scope_key   TEXT    NOT NULL,
    plugin_name TEXT    NOT NULL,
    enabled     INTEGER NOT NULL,
    digest      TEXT    NOT NULL DEFAULT '',
    updated_by  TEXT    NOT NULL DEFAULT '',
    updated_at  INTEGER NOT NULL,
    PRIMARY KEY (scope_key, plugin_name)
);
