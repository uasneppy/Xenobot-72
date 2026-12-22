-- Newcomers (Phase 54).
--
-- chat_newcomer_settings holds a group's newcomer, repeat and reaction rules, one row per chat;
-- a chat without a row has every rule off. repeat_action is 0 Off, 1 Delete, 2 Delete and mute.
-- It is read through the cache key newcomer_settings:<chat>, which skips the in-process layer,
-- and every write drops that key.
--
-- chat_newcomers holds a member the bot saw join while a rule that asks who is new was on. A
-- member without a row counts as trusted. trusted_at is NULL until the member earned or was
-- given trust; the hourly upkeep deletes rows 30 days after trust, or after joining.
--
-- Neither table has a foreign key on the chat. All statements are idempotent.

CREATE TABLE IF NOT EXISTS chat_newcomer_settings (
    chat_id BIGINT PRIMARY KEY,
    no_links BOOLEAN NOT NULL DEFAULT FALSE,
    no_forwards BOOLEAN NOT NULL DEFAULT FALSE,
    no_media BOOLEAN NOT NULL DEFAULT FALSE,
    no_mentions BOOLEAN NOT NULL DEFAULT FALSE,
    ai_only_risky BOOLEAN NOT NULL DEFAULT FALSE,
    reaction_guard BOOLEAN NOT NULL DEFAULT FALSE,
    repeat_action SMALLINT NOT NULL DEFAULT 0
        CONSTRAINT chk_chat_newcomer_settings_repeat CHECK (repeat_action BETWEEN 0 AND 2),
    updated_by BIGINT NOT NULL DEFAULT 0,
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS chat_newcomers (
    chat_id BIGINT NOT NULL,
    user_id BIGINT NOT NULL,
    joined_at TIMESTAMP WITH TIME ZONE NOT NULL,
    clean_messages INTEGER NOT NULL DEFAULT 0,
    last_message_id BIGINT NOT NULL DEFAULT 0,
    wrote BOOLEAN NOT NULL DEFAULT FALSE,
    trusted_at TIMESTAMP WITH TIME ZONE,
    CONSTRAINT pk_chat_newcomers PRIMARY KEY (chat_id, user_id)
);

CREATE INDEX IF NOT EXISTS idx_chat_newcomers_joined ON chat_newcomers (joined_at);
