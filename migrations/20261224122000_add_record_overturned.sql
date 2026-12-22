-- The AI spam page and the kept texts (Phase 53).
--
-- chat_mod_records.overturned marks a decision that said the filter was wrong ("Not spam").
-- corrected_at is also set by Ban and Right, so it cannot be counted for that.
-- chat_mod_evidence.repost_text is the text as it was written, kept only for a repost that is still
-- offered when the stored text had names and numbers removed; the hourly sweep drops it after the
-- evidence's ordinary 7 days.
--
-- Both statements are idempotent.

ALTER TABLE chat_mod_records ADD COLUMN IF NOT EXISTS overturned BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE chat_mod_evidence ADD COLUMN IF NOT EXISTS repost_text VARCHAR(1000) NOT NULL DEFAULT '';
