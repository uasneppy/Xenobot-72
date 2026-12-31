-- Member requirements, the rule against imitating an administrator.
--
-- chat_requirements gets one more action column with the same values as the others: 0 off,
-- 1 warn, 2 kick, 3 ban, 4 mute.
--
--   admin_name_action  the punishment for a member whose name or username copies an
--                      administrator's
--
-- The column is NOT NULL DEFAULT 0 under its own named CHECK (0..4), so a chat with no row
-- and a row written before this file read the rule off. The CHECK is part of the column
-- definition, which keeps the statement idempotent: ADD COLUMN IF NOT EXISTS skips the whole
-- clause when the column already exists.

ALTER TABLE chat_requirements ADD COLUMN IF NOT EXISTS admin_name_action SMALLINT NOT NULL DEFAULT 0 CONSTRAINT chk_chat_requirements_admin_name CHECK (admin_name_action BETWEEN 0 AND 4);
