-- Phase 38 (Remembers): per-group lore written from the message log, dated follow-ups made by the
-- member notes writer and delivered once by a database-driven worker, and two admin switches on
-- chat_presence. Both tables are read fresh (never cached), have no foreign key, and are never part of
-- backup, export, import or reset. Zero means today's behaviour: both switches false, no lore, no rows.

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS lore_enabled BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS followups_enabled BOOLEAN NOT NULL DEFAULT FALSE;

CREATE TABLE IF NOT EXISTS chat_group_lore (
    chat_id     BIGINT      NOT NULL,
    items       TEXT        NOT NULL DEFAULT '',
    last_log_id BIGINT      NOT NULL DEFAULT 0,
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT pk_chat_group_lore PRIMARY KEY (chat_id),
    CONSTRAINT chk_chat_group_lore_items CHECK (char_length(items) <= 4000)
);

CREATE TABLE IF NOT EXISTS chat_followups (
    id          BIGSERIAL PRIMARY KEY,
    chat_id     BIGINT       NOT NULL,
    user_id     BIGINT       NOT NULL,
    message_id  BIGINT       NOT NULL,
    thread_id   BIGINT       NOT NULL DEFAULT 0,
    what        TEXT         NOT NULL,
    event_on    VARCHAR(10)  NOT NULL,
    due_at      TIMESTAMPTZ  NOT NULL,
    state       VARCHAR(8)   NOT NULL DEFAULT 'pending',
    claim_token VARCHAR(32)  NOT NULL DEFAULT '',
    claimed_at  TIMESTAMPTZ  NULL,
    attempts    SMALLINT     NOT NULL DEFAULT 0,
    created_at  TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    CONSTRAINT uk_chat_followups_member_day UNIQUE (chat_id, user_id, event_on),
    CONSTRAINT chk_chat_followups_state CHECK (state IN ('pending', 'acting')),
    CONSTRAINT chk_chat_followups_attempts CHECK (attempts >= 0),
    CONSTRAINT chk_chat_followups_what CHECK (char_length(what) BETWEEN 1 AND 200),
    CONSTRAINT chk_chat_followups_event_on CHECK (char_length(event_on) = 10)
);

CREATE INDEX IF NOT EXISTS idx_chat_followups_due ON chat_followups (due_at) WHERE state = 'pending';

CREATE INDEX IF NOT EXISTS idx_chat_followups_acting ON chat_followups (claimed_at) WHERE state = 'acting';
