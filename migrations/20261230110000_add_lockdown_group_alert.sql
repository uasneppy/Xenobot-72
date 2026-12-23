-- Let a lockdown's alert be posted in the locked group itself.
--
-- An automatic lockdown in a group with neither a Staff Group nor a log channel had nowhere to send its
-- alert. The copy now goes to the group, so chat_lockdown_alerts.dest accepts 'group' beside 'staff' and
-- 'log', and so does chat_lockdown_ban_runs.card_dest, because the alert's Ban button stores where its card
-- lives. Both columns are VARCHAR(8) and the new value has 5 characters, so only the checks change.
--
-- The checks are added again as NOT VALID: every row of the old checks passes the wider ones, and each new
-- or updated row is checked. Every statement can run twice.

ALTER TABLE chat_lockdown_alerts DROP CONSTRAINT IF EXISTS chk_chat_lockdown_alert_dest;

ALTER TABLE chat_lockdown_alerts
ADD CONSTRAINT chk_chat_lockdown_alert_dest
CHECK (dest IN ('staff', 'log', 'group')) NOT VALID;

ALTER TABLE chat_lockdown_ban_runs DROP CONSTRAINT IF EXISTS chk_chat_lockdown_ban_run_dest;

ALTER TABLE chat_lockdown_ban_runs
ADD CONSTRAINT chk_chat_lockdown_ban_run_dest
CHECK (card_dest IN ('staff', 'log', 'group')) NOT VALID;
