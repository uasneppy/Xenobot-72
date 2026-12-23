-- What the AI spam filter thought of a message (Phase 58): its kind and how sure it was, kept in words
-- beside the moderation record and never as a number.
--
-- ai_category is '' when no model gave one (a text an admin had marked, a rule, a command), else the
-- kind of spam. ai_certainty is '' the same way, else 'unsure', 'sure' or 'very'. Both are validated in
-- Go (package modrecords), so a later value needs no migration.
--
-- The index serves the AI spam page's list, the newest rows of one group.
--
-- All statements are idempotent, and a replica on the previous code writes rows without the columns.

ALTER TABLE chat_mod_records ADD COLUMN IF NOT EXISTS ai_category VARCHAR(16) NOT NULL DEFAULT '';

ALTER TABLE chat_mod_records ADD COLUMN IF NOT EXISTS ai_certainty VARCHAR(8) NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_chat_mod_records_chat ON chat_mod_records (chat_id, created_at DESC, id DESC);
