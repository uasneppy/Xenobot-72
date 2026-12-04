-- Extend chat_conversations.audience (0..3) and add trust_level (0..1) for two-level LLM authority.
--
-- Level 1 Access Control (audience):
--   0 = Everyone (default)
--   1 = Admins and approved members
--   2 = Admins only
--   3 = Owner only
--
-- Level 2 Directive Trust (trust_level, active when audience = 0):
--   0 = Admins and owner (default, rolling-deploy zero-value safe)
--   1 = Owner only
--
-- Following 20261126120000_allow_featherless_chat_provider.sql: drop the named audience check
-- plus any legacy constraint mentioning audience, then re-add chk_chat_conversations_audience as
-- NOT VALID, followed by idempotent ADD COLUMN IF NOT EXISTS trust_level with inline CHECK.

ALTER TABLE chat_conversations DROP CONSTRAINT IF EXISTS chk_chat_conversations_audience;

DO $$
DECLARE
    legacy RECORD;
BEGIN
    FOR legacy IN
        SELECT conname
        FROM pg_constraint
        WHERE conrelid = 'chat_conversations'::regclass
          AND contype = 'c'
          AND conname <> 'chk_chat_conversations_audience'
          AND pg_get_constraintdef(oid) LIKE '%audience%'
    LOOP
        EXECUTE format('ALTER TABLE chat_conversations DROP CONSTRAINT %I', legacy.conname);
    END LOOP;
END $$;

ALTER TABLE chat_conversations
ADD CONSTRAINT chk_chat_conversations_audience
CHECK (audience BETWEEN 0 AND 3) NOT VALID;

ALTER TABLE chat_conversations
ADD COLUMN IF NOT EXISTS trust_level SMALLINT NOT NULL DEFAULT 0
CONSTRAINT chk_chat_conversations_trust_level CHECK (trust_level BETWEEN 0 AND 1);
