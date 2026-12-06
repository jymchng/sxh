-- Deferred items of more than one type (local_command records join the
-- user_shell outcomes): an item recorded while a turn is active waits in
-- pending_shell_items and is appended, with this type, when the turn
-- ends.
ALTER TABLE pending_shell_items ADD COLUMN item_type TEXT NOT NULL DEFAULT 'user_shell';
