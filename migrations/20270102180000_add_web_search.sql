-- Web search: the owner's switch that lets conversation replies search the web with the provider's own
-- tool. It is off by default and, like the other switches of chat_conversations, never in a backup.

ALTER TABLE chat_conversations
    ADD COLUMN IF NOT EXISTS web_search_enabled BOOLEAN NOT NULL DEFAULT FALSE;
