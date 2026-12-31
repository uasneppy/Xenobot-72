-- Admin guard.
--
-- chat_admin_guard holds a group's switch, one row per chat; a chat without a row has the
-- guard off. chat_admin_guard_pauses holds the admins the bot has stopped obeying in a chat
-- until the owner decides, one row per chat and admin; removed is how many people they had
-- removed. The pauses live here and not in Redis, so a restart or a flush frees nobody. The
-- insert of a pause has one winner, which is the caller that alerts.
--
-- Both are read through the cache key admin_guard:<chat>, which skips the in-process layer,
-- and every write drops that key. Turning the guard off deletes the chat's pauses. Neither
-- table has a foreign key, and neither is ever exported, imported, reset or copied.
--
-- Both statements are idempotent.

CREATE TABLE IF NOT EXISTS chat_admin_guard (
    chat_id BIGINT PRIMARY KEY,
    enabled BOOLEAN NOT NULL DEFAULT FALSE,
    updated_by BIGINT NOT NULL DEFAULT 0,
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS chat_admin_guard_pauses (
    chat_id BIGINT NOT NULL,
    user_id BIGINT NOT NULL,
    removed INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
    CONSTRAINT pk_chat_admin_guard_pauses PRIMARY KEY (chat_id, user_id)
);
