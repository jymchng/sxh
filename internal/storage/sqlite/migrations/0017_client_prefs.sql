-- 0017_client_prefs.sql — per-principal client preferences (PART-D: HUB-18).
--
-- One JSON document per (principal, key): the hub's pins, order,
-- collapsed groups, grouping and seen markers under key "hub", shared by
-- every client of the same principal (client.prefs.get / client.prefs.set).
-- revision starts at 1 and grows by one per write.

CREATE TABLE IF NOT EXISTS client_prefs (
    principal  TEXT    NOT NULL,
    key        TEXT    NOT NULL,
    value      TEXT    NOT NULL,
    revision   INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    updated_by TEXT    NOT NULL DEFAULT '',
    PRIMARY KEY (principal, key)
);
