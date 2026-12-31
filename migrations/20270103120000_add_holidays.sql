-- Holiday greetings: the admins' Holidays switch and the group's country on chat_presence.

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS holidays_enabled BOOLEAN NOT NULL DEFAULT false;

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS holiday_country VARCHAR(2) NOT NULL DEFAULT ''
    CONSTRAINT chk_chat_presence_holiday_country
    CHECK (holiday_country IN ('', 'ua', 'pl', 'de', 'cz', 'gb', 'us', 'ca', 'fr', 'es', 'pt', 'br'));

CREATE INDEX IF NOT EXISTS idx_chat_presence_holidays
    ON chat_presence (chat_id)
    WHERE holidays_enabled;
