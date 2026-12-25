-- Where a federation ban really banned someone, so /unfban lifts only those bans. A ban stored
-- before this migration is not tracked and is lifted as before.
ALTER TABLE federation_bans ADD COLUMN IF NOT EXISTS tracked BOOLEAN NOT NULL DEFAULT FALSE;

CREATE TABLE IF NOT EXISTS federation_ban_chats (
    fed_id  VARCHAR(36) NOT NULL,
    chat_id BIGINT      NOT NULL,
    user_id BIGINT      NOT NULL,
    CONSTRAINT pk_federation_ban_chats PRIMARY KEY (fed_id, chat_id, user_id)
);

CREATE INDEX IF NOT EXISTS idx_federation_ban_chats_user ON federation_ban_chats (user_id, chat_id);
