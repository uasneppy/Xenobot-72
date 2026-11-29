-- The captcha's failure mute carries an end date marker (MAL-02): restrictChatMember is sent with
-- until_date = mute_until, and the fallback unmute worker and /captcha off lift a mute only while
-- the member's live restriction still ends at that marker, so a restriction an admin placed after
-- the captcha mute is never replaced by the group's defaults.
--
-- Zero means "no marker": a row that schedules the retry of the challenge mute's unmute (which has
-- no end date), and every row written before this migration, read exactly as they did.

ALTER TABLE captcha_muted_users
    ADD COLUMN IF NOT EXISTS mute_until BIGINT NOT NULL DEFAULT 0;
