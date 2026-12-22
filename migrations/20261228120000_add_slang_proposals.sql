-- Phase 56 (Group slang): words the lore writer suggests for the admins to approve, and the admins'
-- Group slang switch on chat_presence.
--
-- chat_slang_proposals holds 'new' rows (waiting, at most 20 a group) and 'never' rows (terms an admin
-- refused, the newest 200 a group). term_key is the folded term, so one word is one row. A row reaches no
-- prompt and names no member. It is read fresh, never cached, never exported or copied.
--
-- There is no foreign key on the chat. The statements are idempotent.

ALTER TABLE chat_presence
    ADD COLUMN IF NOT EXISTS slang_enabled BOOLEAN NOT NULL DEFAULT FALSE;

CREATE TABLE IF NOT EXISTS chat_slang_proposals (
    id         BIGSERIAL    PRIMARY KEY,
    chat_id    BIGINT       NOT NULL,
    term       VARCHAR(40)  NOT NULL,
    term_key   TEXT         NOT NULL,
    meaning    VARCHAR(160) NOT NULL,
    state      VARCHAR(5)   NOT NULL DEFAULT 'new',
    created_at TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    CONSTRAINT chk_chat_slang_proposals_term CHECK (char_length(term) BETWEEN 2 AND 40),
    CONSTRAINT chk_chat_slang_proposals_meaning CHECK (char_length(meaning) BETWEEN 5 AND 160),
    CONSTRAINT chk_chat_slang_proposals_state CHECK (state IN ('new', 'never')),
    CONSTRAINT uk_chat_slang_proposals_term UNIQUE (chat_id, term_key)
);
