-- A group's avoided phrases on chat_presence (Phase 48): up to 20 short phrases, each with an action
-- (cut, retry or silent), that the admins ask the bot not to use in its replies.
--
-- Stored one entry per line as "action<TAB>phrase" in admin-configurable chat_presence (strictly
-- isolated from Owner-only chat_conversations). Read through the skipLocal cache key
-- chat_presence:<chat>; every write drops that key. An empty text means "no avoided phrases", so a row
-- written before this migration, and a value an older build cached, read exactly as they did. The named
-- CHECK constraint is inline on ADD COLUMN IF NOT EXISTS so re-running the migration on PostgreSQL skips
-- the clause idempotently.

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS avoid_phrases TEXT NOT NULL DEFAULT ''
    CONSTRAINT chk_chat_presence_avoid_phrases CHECK (char_length(avoid_phrases) <= 1600);
