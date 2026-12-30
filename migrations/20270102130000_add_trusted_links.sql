-- Trusted links.
--
-- chat_trusted_links holds the websites and Telegram chats a group's admins trust: a host such
-- as example.com, or t.me/<name>. A message whose every link leads to one of them passes the url
-- lock and the newcomers' No links rule. It is read through the cache key trusted_links:<chat>,
-- which skips the in-process layer, and every write drops that key. It is part of no backup and
-- has no foreign key on the chat.
--
-- The statement is idempotent.

CREATE TABLE IF NOT EXISTS chat_trusted_links (
    id BIGSERIAL PRIMARY KEY,
    chat_id BIGINT NOT NULL,
    entry VARCHAR(255) NOT NULL,
    created_by BIGINT NOT NULL DEFAULT 0,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
    CONSTRAINT uk_chat_trusted_links_entry UNIQUE (chat_id, entry)
);
