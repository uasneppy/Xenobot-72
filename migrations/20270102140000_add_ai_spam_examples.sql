-- Learn from corrections.
--
-- ai_spam_settings.learn_corrections has the AI spam filter send, with each message it judges, a few
-- messages the group's admins called fine or spam. Off by default. No text is stored for it: the
-- examples are read from the evidence the group already keeps.
--
-- The statement is idempotent.

ALTER TABLE ai_spam_settings ADD COLUMN IF NOT EXISTS learn_corrections BOOLEAN NOT NULL DEFAULT FALSE;
