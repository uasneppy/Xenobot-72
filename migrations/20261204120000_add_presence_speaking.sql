-- Per-group speaking settings on chat_presence (Phase 37): how often the bot speaks up unprompted
-- (chime-ins), the tone it uses, whether it follows the group's own message style, the topics it
-- speaks up about, and a short character card written by the group's admins.
--
-- Stored in admin-configurable chat_presence (strictly isolated from Owner-only chat_conversations).
-- Read through the skipLocal cache key chat_presence:<chat>; every write drops that key. Zero means
-- today's behaviour everywhere (chime_mode 0 is "off", tone 0 is the persona as it is, voice_match
-- false, empty text is "no topics" and "no card"), so a row written before this migration, and a value
-- an older build cached, read exactly as they did. Named CHECK constraints are inline on ADD COLUMN IF
-- NOT EXISTS so re-running the migration on PostgreSQL skips each clause idempotently.

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS chime_mode SMALLINT NOT NULL DEFAULT 0
    CONSTRAINT chk_chat_presence_chime_mode CHECK (chime_mode BETWEEN 0 AND 3);

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS tone SMALLINT NOT NULL DEFAULT 0
    CONSTRAINT chk_chat_presence_tone CHECK (tone BETWEEN 0 AND 3);

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS voice_match BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS chime_topics TEXT NOT NULL DEFAULT ''
    CONSTRAINT chk_chat_presence_chime_topics CHECK (char_length(chime_topics) <= 400);

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS character_card TEXT NOT NULL DEFAULT ''
    CONSTRAINT chk_chat_presence_character_card CHECK (char_length(character_card) <= 400);
