-- The link targets a deleted message's text does not show (Phase 53), one per line. They are kept
-- beside the text, not in it: the log post and the /history view show them, a repost does not send
-- them.
--
-- The statement is idempotent.

ALTER TABLE chat_mod_evidence ADD COLUMN IF NOT EXISTS links TEXT NOT NULL DEFAULT '';
