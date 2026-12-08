-- Phase 47 (Feature Discoverability, Birthdays, Milestones & Full Parity): the admins' Birthdays,
-- Milestones and Welcome-backs switches on chat_presence, the birthday greeting hour, and the three
-- tables the community features keep their runtime facts in.
--
-- chat_member_birthdays, chat_milestones and chat_member_activity are read fresh, never cached, have
-- no foreign key and are never exported, imported or copied. chat_member_birthdays holds a month, a
-- day and the last greeted year and nothing else: no birth year, age, name or time.
--
-- birthday_hour accepts 0 (read as 9 by the code) so a direct insert that omits the column, in a test
-- or from an older build, never fails.

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS birthdays_enabled BOOLEAN NOT NULL DEFAULT false;

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS birthday_hour SMALLINT NOT NULL DEFAULT 9;

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS milestones_enabled BOOLEAN NOT NULL DEFAULT false;

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS welcome_back_enabled BOOLEAN NOT NULL DEFAULT false;

DO $$ BEGIN
    ALTER TABLE chat_presence
        ADD CONSTRAINT chk_chat_presence_birthday_hour
        CHECK (birthday_hour = 0 OR birthday_hour BETWEEN 6 AND 12) NOT VALID;
EXCEPTION
    WHEN duplicate_object THEN NULL;
END $$;

CREATE INDEX IF NOT EXISTS idx_chat_presence_birthdays
    ON chat_presence (chat_id)
    WHERE birthdays_enabled;

CREATE TABLE IF NOT EXISTS chat_member_birthdays (
    chat_id BIGINT NOT NULL,
    user_id BIGINT NOT NULL,
    birth_month SMALLINT NOT NULL,
    birth_day SMALLINT NOT NULL,
    last_greeted_year INTEGER NOT NULL DEFAULT 0,
    CONSTRAINT pk_chat_member_birthdays PRIMARY KEY (chat_id, user_id),
    CONSTRAINT chk_chat_member_birthdays_month CHECK (birth_month BETWEEN 1 AND 12),
    CONSTRAINT chk_chat_member_birthdays_day CHECK (birth_day BETWEEN 1 AND 31),
    CONSTRAINT chk_chat_member_birthdays_date CHECK (birth_day <= CASE WHEN birth_month = 2 THEN 29 WHEN birth_month IN (4, 6, 9, 11) THEN 30 ELSE 31 END),
    CONSTRAINT chk_chat_member_birthdays_greeted CHECK (last_greeted_year >= 0)
);

CREATE INDEX IF NOT EXISTS idx_chat_member_birthdays_day
    ON chat_member_birthdays (chat_id, birth_month, birth_day);

CREATE TABLE IF NOT EXISTS chat_milestones (
    chat_id BIGINT NOT NULL,
    high_water BIGINT NOT NULL DEFAULT 0,
    updated_unix BIGINT NOT NULL DEFAULT 0,
    CONSTRAINT pk_chat_milestones PRIMARY KEY (chat_id),
    CONSTRAINT chk_chat_milestones_high_water CHECK (high_water >= 0)
);

CREATE TABLE IF NOT EXISTS chat_member_activity (
    chat_id BIGINT NOT NULL,
    user_id BIGINT NOT NULL,
    first_seen_unix BIGINT NOT NULL DEFAULT 0,
    last_seen_unix BIGINT NOT NULL DEFAULT 0,
    active_days INTEGER NOT NULL DEFAULT 0,
    last_active_day INTEGER NOT NULL DEFAULT 0,
    welcomed_back_unix BIGINT NOT NULL DEFAULT 0,
    CONSTRAINT pk_chat_member_activity PRIMARY KEY (chat_id, user_id),
    CONSTRAINT chk_chat_member_activity_days CHECK (active_days >= 0)
);
