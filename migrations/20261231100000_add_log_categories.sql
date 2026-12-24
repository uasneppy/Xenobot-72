-- Three more log categories: what happens to the group itself (chat), members' new names (names) and
-- edited or deleted message texts (messages). The last one keeps members' texts, so it starts off.
ALTER TABLE log_channels ADD COLUMN IF NOT EXISTS cat_chat BOOLEAN NOT NULL DEFAULT TRUE;
ALTER TABLE log_channels ADD COLUMN IF NOT EXISTS cat_names BOOLEAN NOT NULL DEFAULT TRUE;
ALTER TABLE log_channels ADD COLUMN IF NOT EXISTS cat_messages BOOLEAN NOT NULL DEFAULT FALSE;
