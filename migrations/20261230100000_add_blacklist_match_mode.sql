-- Blocked words match whole words (Phase 57): how each entry of a group's list matches.
--
-- match_mode is 0 for a word stored before this file, which matches anywhere in a message, as it always
-- did. An entry added since has bit 4 set; bit 1 says no word may go on past its left edge, bit 2 the same
-- for its right edge, so 7 is a whole word, 5 is typed "word*", 6 "*word" and 4 "*word*". The word itself is
-- stored without stars and quotes.
--
-- A replica on the previous code writes rows without the column, which read 0.
--
-- The CHECK is part of the column definition because PostgreSQL has no ADD CONSTRAINT IF NOT EXISTS, which
-- keeps the statement idempotent.

ALTER TABLE blacklists ADD COLUMN IF NOT EXISTS match_mode SMALLINT NOT NULL DEFAULT 0
    CONSTRAINT chk_blacklists_match_mode CHECK (match_mode = 0 OR match_mode BETWEEN 4 AND 7);
