-- Daily memory (phase 61): the days and months the bot remembers, their points and the links of
-- each point to people and messages, the members who asked not to be written about, the group's open
-- plans, and the switches. There are no foreign keys: the repositories delete points and links
-- together, under a per-chat lock.
--
-- Of this, only the two chat_presence switches (plans_enabled and ritual_memory) travel in backups. The
-- tables and the two chat_conversations columns are never exported, imported or copied, and are never
-- reset except chat_plans: a presence reset, or an import that turns Group plans off, deletes a group's
-- plans.
--
-- A chat_days row of kind 'gone' is a deleted day: it holds nothing and only stops the writer from
-- writing that date again. A month's day column is its first day and days is how many it folded.

ALTER TABLE chat_conversations
    ADD COLUMN IF NOT EXISTS days_enabled BOOLEAN NOT NULL DEFAULT FALSE;

-- The provider the owner agreed to when turning Daily memory on.
ALTER TABLE chat_conversations
    ADD COLUMN IF NOT EXISTS days_writer VARCHAR(16) NOT NULL DEFAULT '';

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS plans_enabled BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS ritual_memory BOOLEAN NOT NULL DEFAULT FALSE;

CREATE TABLE IF NOT EXISTS chat_days (
    id          BIGSERIAL    PRIMARY KEY,
    chat_id     BIGINT       NOT NULL,
    kind        VARCHAR(8)   NOT NULL,
    day         VARCHAR(10)  NOT NULL,
    days        INT          NOT NULL DEFAULT 1,
    mood        VARCHAR(160) NOT NULL DEFAULT '',
    messages    INT          NOT NULL DEFAULT 0,
    last_log_id BIGINT       NOT NULL DEFAULT 0,
    created_at  TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    CONSTRAINT chk_chat_days_kind CHECK (kind IN ('notes', 'day', 'month', 'gone')),
    CONSTRAINT chk_chat_days_day CHECK (char_length(day) = 10),
    CONSTRAINT chk_chat_days_days CHECK (days >= 0),
    CONSTRAINT chk_chat_days_messages CHECK (messages >= 0),
    CONSTRAINT uk_chat_days_date UNIQUE (chat_id, kind, day)
);

CREATE TABLE IF NOT EXISTS chat_day_points (
    id      BIGSERIAL PRIMARY KEY,
    chat_id BIGINT    NOT NULL,
    day_id  BIGINT    NOT NULL,
    pos     INT       NOT NULL DEFAULT 0,
    text    TEXT      NOT NULL,
    own     BOOLEAN   NOT NULL DEFAULT FALSE,
    fit     BOOLEAN   NOT NULL DEFAULT FALSE,
    offered BOOLEAN   NOT NULL DEFAULT FALSE,
    CONSTRAINT chk_chat_day_points_text CHECK (char_length(text) BETWEEN 1 AND 200)
);

CREATE INDEX IF NOT EXISTS idx_chat_day_points_day ON chat_day_points (chat_id, day_id);

-- kind: 'a' the point is about a member, 's' a member wrote a source message, 'm' a source message.
CREATE TABLE IF NOT EXISTS chat_day_links (
    point_id BIGINT     NOT NULL,
    chat_id  BIGINT     NOT NULL,
    kind     VARCHAR(1) NOT NULL,
    ref      BIGINT     NOT NULL,
    CONSTRAINT pk_chat_day_links PRIMARY KEY (point_id, kind, ref),
    CONSTRAINT chk_chat_day_links_kind CHECK (kind IN ('a', 's', 'm'))
);

CREATE INDEX IF NOT EXISTS idx_chat_day_links_ref ON chat_day_links (chat_id, kind, ref);

CREATE INDEX IF NOT EXISTS idx_chat_day_links_about ON chat_day_links (ref) WHERE kind = 'a';

CREATE TABLE IF NOT EXISTS chat_memory_optouts (
    chat_id    BIGINT      NOT NULL,
    user_id    BIGINT      NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT pk_chat_memory_optouts PRIMARY KEY (chat_id, user_id)
);

CREATE TABLE IF NOT EXISTS chat_plans (
    id          BIGSERIAL    PRIMARY KEY,
    chat_id     BIGINT       NOT NULL,
    thread_id   BIGINT       NOT NULL DEFAULT 0,
    what        VARCHAR(120) NOT NULL,
    on_day      VARCHAR(10)  NOT NULL,
    at_time     VARCHAR(5)   NOT NULL DEFAULT '',
    source_ids  TEXT         NOT NULL DEFAULT '[]',
    msg_ids     TEXT         NOT NULL DEFAULT '[]',
    made_at     TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    next        VARCHAR(8)   NOT NULL,
    due_at      TIMESTAMPTZ  NOT NULL,
    state       VARCHAR(8)   NOT NULL DEFAULT 'pending',
    claim_token VARCHAR(32)  NOT NULL DEFAULT '',
    claimed_at  TIMESTAMPTZ,
    attempts    INT          NOT NULL DEFAULT 0,
    CONSTRAINT chk_chat_plans_what CHECK (char_length(what) BETWEEN 3 AND 120),
    CONSTRAINT chk_chat_plans_on_day CHECK (char_length(on_day) = 10),
    CONSTRAINT chk_chat_plans_at_time CHECK (at_time = '' OR char_length(at_time) = 5),
    CONSTRAINT chk_chat_plans_next CHECK (next IN ('before', 'after')),
    CONSTRAINT chk_chat_plans_state CHECK (state IN ('pending', 'acting')),
    CONSTRAINT chk_chat_plans_attempts CHECK (attempts >= 0)
);

CREATE INDEX IF NOT EXISTS idx_chat_plans_due ON chat_plans (due_at) WHERE state = 'pending';

CREATE INDEX IF NOT EXISTS idx_chat_plans_chat ON chat_plans (chat_id);
