-- Phase 39 (Shows Up): reaction commands (translate, remind, highlight), sticker and GIF answers and timezone
-- rituals. chat_reminders holds one member's request to be reminded about one message: IDs and a due time,
-- never text, delivered once by a database-driven worker. chat_presence_media holds the stickers and GIFs a
-- group's admins added (at most 10 a group, a cap the code checks). Six admin switches on chat_presence and a
-- partial index over the groups with a ritual on. Both tables are read fresh (never cached), have no foreign
-- key, and are never exported, imported or copied; a presence reset deletes their rows. Zero means today's
-- behaviour: every switch false, no reminder, no item.

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS react_translate BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS react_remind BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS react_highlight BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS media_banter BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS ritual_morning BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS ritual_night BOOLEAN NOT NULL DEFAULT FALSE;

CREATE INDEX IF NOT EXISTS idx_chat_presence_rituals ON chat_presence (chat_id) WHERE ritual_morning OR ritual_night;

CREATE TABLE IF NOT EXISTS chat_reminders (
    id          BIGSERIAL PRIMARY KEY,
    chat_id     BIGINT       NOT NULL,
    user_id     BIGINT       NOT NULL,
    message_id  BIGINT       NOT NULL,
    thread_id   BIGINT       NOT NULL DEFAULT 0,
    due_at      TIMESTAMPTZ  NOT NULL,
    state       VARCHAR(8)   NOT NULL DEFAULT 'pending',
    claim_token VARCHAR(32)  NOT NULL DEFAULT '',
    claimed_at  TIMESTAMPTZ  NULL,
    attempts    SMALLINT     NOT NULL DEFAULT 0,
    created_at  TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    CONSTRAINT uk_chat_reminders_member_msg UNIQUE (chat_id, user_id, message_id),
    CONSTRAINT chk_chat_reminders_state CHECK (state IN ('pending', 'acting')),
    CONSTRAINT chk_chat_reminders_attempts CHECK (attempts >= 0)
);

CREATE INDEX IF NOT EXISTS idx_chat_reminders_due ON chat_reminders (due_at) WHERE state = 'pending';

CREATE INDEX IF NOT EXISTS idx_chat_reminders_acting ON chat_reminders (claimed_at) WHERE state = 'acting';

CREATE TABLE IF NOT EXISTS chat_presence_media (
    id             BIGSERIAL PRIMARY KEY,
    chat_id        BIGINT       NOT NULL,
    kind           VARCHAR(8)   NOT NULL,
    file_id        TEXT         NOT NULL,
    file_unique_id VARCHAR(64)  NOT NULL,
    label          VARCHAR(16)  NOT NULL DEFAULT '',
    added_by       BIGINT       NOT NULL DEFAULT 0,
    created_at     TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    CONSTRAINT uk_chat_presence_media_unique UNIQUE (chat_id, file_unique_id),
    CONSTRAINT chk_chat_presence_media_kind CHECK (kind IN ('sticker', 'gif')),
    CONSTRAINT chk_chat_presence_media_file_id CHECK (char_length(file_id) BETWEEN 1 AND 255),
    CONSTRAINT chk_chat_presence_media_unique CHECK (char_length(file_unique_id) BETWEEN 1 AND 64)
);

CREATE INDEX IF NOT EXISTS idx_chat_presence_media_chat ON chat_presence_media (chat_id);
