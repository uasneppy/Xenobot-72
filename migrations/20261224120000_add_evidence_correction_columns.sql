-- What a correction of an AI deletion needs beside the kept text (Phase 53).
--
-- fingerprint is what a "good" or "bad" mark on the deleted message would be about. It cannot be
-- computed from the kept text, which is cut and holds no link targets. repost is '' until "Not
-- spam" offers to post the text again, then 'offered', then 'done': moving it with one conditional
-- update makes a repost happen once.
--
-- All statements are idempotent.

ALTER TABLE chat_mod_evidence ADD COLUMN IF NOT EXISTS fingerprint VARCHAR(32) NOT NULL DEFAULT '';

ALTER TABLE chat_mod_evidence ADD COLUMN IF NOT EXISTS repost VARCHAR(8) NOT NULL DEFAULT '';
