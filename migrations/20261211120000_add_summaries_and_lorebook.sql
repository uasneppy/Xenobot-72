-- Phase 49 (Longer Memory): per-group rolling topic summaries, an admin-written keyword lorebook,
-- and the admins' Summaries switch on chat_presence.
--
-- chat_topic_summaries is read fresh, never cached, never exported or copied, and deleted by
-- Conversations Off, Message log Off, Summaries Off, /forgetme, /aiforget (thread), and /reset.
-- chat_lorebook is cached under skipLocal cache key chat_lorebook:<chat> (dropped on every write)
-- and travels in backups as the 22nd module.

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS summaries_enabled BOOLEAN NOT NULL DEFAULT FALSE;

CREATE TABLE IF NOT EXISTS chat_topic_summaries (
    chat_id     BIGINT      NOT NULL,
    thread_id   BIGINT      NOT NULL DEFAULT 0,
    summary     TEXT        NOT NULL DEFAULT '',
    last_log_id BIGINT      NOT NULL DEFAULT 0,
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT pk_chat_topic_summaries PRIMARY KEY (chat_id, thread_id),
    CONSTRAINT chk_chat_topic_summaries_summary CHECK (char_length(summary) <= 1500)
);

CREATE TABLE IF NOT EXISTS chat_lorebook (
    id             BIGSERIAL   PRIMARY KEY,
    chat_id        BIGINT      NOT NULL,
    title          VARCHAR(40) NOT NULL,
    keys           TEXT        NOT NULL DEFAULT '',
    secondary_keys TEXT        NOT NULL DEFAULT '',
    logic          SMALLINT    NOT NULL DEFAULT 0,
    content        TEXT        NOT NULL,
    always         BOOLEAN     NOT NULL DEFAULT FALSE,
    chance_pct     SMALLINT    NOT NULL DEFAULT 100,
    sticky         SMALLINT    NOT NULL DEFAULT 0,
    cooldown       SMALLINT    NOT NULL DEFAULT 0,
    delay          SMALLINT    NOT NULL DEFAULT 0,
    enabled        BOOLEAN     NOT NULL DEFAULT TRUE,
    created_by     BIGINT      NOT NULL DEFAULT 0,
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT chk_chat_lorebook_title CHECK (char_length(title) BETWEEN 1 AND 40),
    CONSTRAINT chk_chat_lorebook_logic CHECK (logic BETWEEN 0 AND 2),
    CONSTRAINT chk_chat_lorebook_content CHECK (char_length(content) BETWEEN 1 AND 1000),
    CONSTRAINT chk_chat_lorebook_chance_pct CHECK (chance_pct BETWEEN 1 AND 100),
    CONSTRAINT chk_chat_lorebook_sticky CHECK (sticky BETWEEN 0 AND 50),
    CONSTRAINT chk_chat_lorebook_cooldown CHECK (cooldown BETWEEN 0 AND 50),
    CONSTRAINT chk_chat_lorebook_delay CHECK (delay BETWEEN 0 AND 50),
    CONSTRAINT uk_chat_lorebook_title UNIQUE (chat_id, title)
);
