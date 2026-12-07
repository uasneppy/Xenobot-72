-- Phase 45 (Natural Presence Upgrade): active-floor conversation window, vision-aware chime-ins,
-- chime media drops, configurable ritual morning/night hours, dedicated ritual forum topic thread ID,
-- and Weekly Facility Digest settings on chat_presence.
--
-- Rebuilds idx_chat_presence_rituals so digest-only groups are covered without full-table scans.
-- Zero touches to chat_presence_media (Mood tags reuse existing label VARCHAR(16)).

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS active_floor BOOLEAN NOT NULL DEFAULT false;

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS chime_media BOOLEAN NOT NULL DEFAULT false;

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS chime_media_drop BOOLEAN NOT NULL DEFAULT false;

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS ritual_morning_hour SMALLINT NOT NULL DEFAULT 9;

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS ritual_night_hour SMALLINT NOT NULL DEFAULT 22;

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS ritual_thread_id BIGINT NOT NULL DEFAULT 0;

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS weekly_digest BOOLEAN NOT NULL DEFAULT false;

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS digest_weekday SMALLINT NOT NULL DEFAULT 0;

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS digest_hour SMALLINT NOT NULL DEFAULT 20;

DO $$ BEGIN
    ALTER TABLE chat_presence
        ADD CONSTRAINT chk_chat_presence_ritual_morning_hour
        CHECK (ritual_morning_hour BETWEEN 5 AND 12) NOT VALID;
EXCEPTION
    WHEN duplicate_object THEN NULL;
END $$;

DO $$ BEGIN
    ALTER TABLE chat_presence
        ADD CONSTRAINT chk_chat_presence_ritual_night_hour
        CHECK (ritual_night_hour BETWEEN 18 AND 23) NOT VALID;
EXCEPTION
    WHEN duplicate_object THEN NULL;
END $$;

DO $$ BEGIN
    ALTER TABLE chat_presence
        ADD CONSTRAINT chk_chat_presence_ritual_thread_id
        CHECK (ritual_thread_id >= 0) NOT VALID;
EXCEPTION
    WHEN duplicate_object THEN NULL;
END $$;

DO $$ BEGIN
    ALTER TABLE chat_presence
        ADD CONSTRAINT chk_chat_presence_digest_weekday
        CHECK (digest_weekday BETWEEN 0 AND 6) NOT VALID;
EXCEPTION
    WHEN duplicate_object THEN NULL;
END $$;

DO $$ BEGIN
    ALTER TABLE chat_presence
        ADD CONSTRAINT chk_chat_presence_digest_hour
        CHECK (digest_hour IN (9, 12, 18, 20, 21)) NOT VALID;
EXCEPTION
    WHEN duplicate_object THEN NULL;
END $$;

DROP INDEX IF EXISTS idx_chat_presence_rituals;

CREATE INDEX IF NOT EXISTS idx_chat_presence_rituals
    ON chat_presence (chat_id)
    WHERE ritual_morning OR ritual_night OR weekly_digest;
