-- Phase 51 (The record): one row per moderation decision the bot carried out.
--
-- Read fresh, never cached, never in backup, copy or reset. Action, source and actor kind are
-- validated in Go (package modrecords), so a later value needs no migration. until_at is the
-- end of a timed action. corrected_by, corrected_at and practice are written by Phase 53.

CREATE TABLE IF NOT EXISTS chat_mod_records (
    id             BIGSERIAL    PRIMARY KEY,
    chat_id        BIGINT       NOT NULL DEFAULT 0,
    target_id      BIGINT       NOT NULL DEFAULT 0,
    target_is_chat BOOLEAN      NOT NULL DEFAULT FALSE,
    actor_kind     VARCHAR(16)  NOT NULL DEFAULT '',
    actor_id       BIGINT       NOT NULL DEFAULT 0,
    action         VARCHAR(16)  NOT NULL DEFAULT '',
    source         VARCHAR(16)  NOT NULL DEFAULT '',
    practice       BOOLEAN      NOT NULL DEFAULT FALSE,
    reason         VARCHAR(500) NOT NULL DEFAULT '',
    until_at       TIMESTAMPTZ,
    message_id     BIGINT       NOT NULL DEFAULT 0,
    corrected_by   BIGINT       NOT NULL DEFAULT 0,
    corrected_at   TIMESTAMPTZ,
    created_at     TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_chat_mod_records_target ON chat_mod_records (chat_id, target_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_chat_mod_records_member ON chat_mod_records (target_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_chat_mod_records_created ON chat_mod_records (created_at);
