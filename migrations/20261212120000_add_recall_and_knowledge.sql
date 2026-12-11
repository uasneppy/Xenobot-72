-- Phase 50 (Recall): long-term recall chunks embedded from the message log, an admin-written
-- knowledge base, and the owners' Recall and Describe pictures switches on chat_conversations.
--
-- chat_recall_chunks and chat_kb_chunks hold binary-packed float32 embeddings (768 values,
-- 3072 bytes) in BYTEA columns; similarity is computed in Go over a chat's newest chunks, so
-- no database extension is needed. Both stores are read fresh, never cached, never exported
-- or copied. Recall chunks are deleted by the Recall switch Off, Message log Off,
-- Conversations Off, /forgetme (whole chunk), a seen leave, /aiforget, /reset and the 90-day
-- sweep. Knowledge documents are deleted by the Knowledge page, /reset and Conversations Off.

ALTER TABLE chat_conversations
    ADD COLUMN IF NOT EXISTS recall_enabled BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE chat_conversations
    ADD COLUMN IF NOT EXISTS captions_enabled BOOLEAN NOT NULL DEFAULT FALSE;

CREATE TABLE IF NOT EXISTS chat_recall_chunks (
    id           BIGSERIAL   PRIMARY KEY,
    chat_id      BIGINT      NOT NULL,
    thread_id    BIGINT      NOT NULL DEFAULT 0,
    first_msg_id BIGINT      NOT NULL DEFAULT 0,
    last_msg_id  BIGINT      NOT NULL DEFAULT 0,
    msg_ids      TEXT        NOT NULL DEFAULT '[]',
    user_ids     TEXT        NOT NULL DEFAULT '[]',
    text         TEXT        NOT NULL DEFAULT '',
    embedding    BYTEA       NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT chk_chat_recall_chunks_text CHECK (char_length(text) <= 1200),
    CONSTRAINT chk_chat_recall_chunks_embedding CHECK (octet_length(embedding) <= 3072 AND octet_length(embedding) % 4 = 0),
    CONSTRAINT uk_chat_recall_chunks_range UNIQUE (chat_id, thread_id, first_msg_id, last_msg_id)
);

CREATE INDEX IF NOT EXISTS idx_chat_recall_chunks_chat_id ON chat_recall_chunks (chat_id, id DESC);

CREATE TABLE IF NOT EXISTS chat_kb_docs (
    id         BIGSERIAL   PRIMARY KEY,
    chat_id    BIGINT      NOT NULL,
    title      VARCHAR(40) NOT NULL,
    bytes      INT         NOT NULL,
    added_by   BIGINT      NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT chk_chat_kb_docs_title CHECK (char_length(title) BETWEEN 1 AND 40),
    CONSTRAINT chk_chat_kb_docs_bytes CHECK (bytes BETWEEN 1 AND 204800)
);

CREATE TABLE IF NOT EXISTS chat_kb_chunks (
    id        BIGSERIAL PRIMARY KEY,
    chat_id   BIGINT    NOT NULL,
    doc_id    BIGINT    NOT NULL,
    seq       INT       NOT NULL DEFAULT 0,
    text      TEXT      NOT NULL DEFAULT '',
    embedding BYTEA     NOT NULL DEFAULT '',
    CONSTRAINT chk_chat_kb_chunks_text CHECK (char_length(text) <= 2000),
    CONSTRAINT chk_chat_kb_chunks_embedding CHECK (octet_length(embedding) <= 3072 AND octet_length(embedding) % 4 = 0)
);

CREATE INDEX IF NOT EXISTS idx_chat_kb_chunks_chat_doc ON chat_kb_chunks (chat_id, doc_id);
