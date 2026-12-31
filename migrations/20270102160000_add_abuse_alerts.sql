-- Abuse alerts: with the switch on, the AI spam filter's request also asks whether a message threatens or
-- harasses a person, and the group's admins are told in the log channel. Off by default.
--
-- Idempotent, and a replica on the previous code writes rows without the column.

ALTER TABLE ai_spam_settings ADD COLUMN IF NOT EXISTS abuse_alerts BOOLEAN NOT NULL DEFAULT FALSE;
