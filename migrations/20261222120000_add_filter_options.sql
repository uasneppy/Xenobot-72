-- Filter options (Phase 52).
--
-- chat_filter_options holds a group's switches for what its word filters catch, one row per
-- chat; a chat without a row has every switch off. catch_disguised makes the blacklist also
-- match a word written with look-alike letters or invisible characters. It is read through
-- the cache key filter_options:<chat>, which skips the in-process layer, and every write
-- drops that key. It has no foreign key on the chat.
--
-- ai_spam_settings.delete_images lets the AI spam filter delete spam pictures; it is off for
-- every group.
--
-- Both statements are idempotent.

CREATE TABLE IF NOT EXISTS chat_filter_options (
    chat_id BIGINT PRIMARY KEY,
    catch_disguised BOOLEAN NOT NULL DEFAULT FALSE,
    updated_by BIGINT NOT NULL DEFAULT 0,
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
);

ALTER TABLE ai_spam_settings ADD COLUMN IF NOT EXISTS delete_images BOOLEAN NOT NULL DEFAULT FALSE;
