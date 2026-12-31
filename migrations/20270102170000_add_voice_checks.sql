-- Check voice messages.
--
-- ai_spam_settings.voice_checks has the AI spam filter check the voice messages, audio files and round
-- video messages of new members: Google writes down what is said and the filter judges those words.
-- Off by default.
--
-- The statement is idempotent.

ALTER TABLE ai_spam_settings ADD COLUMN IF NOT EXISTS voice_checks BOOLEAN NOT NULL DEFAULT FALSE;
