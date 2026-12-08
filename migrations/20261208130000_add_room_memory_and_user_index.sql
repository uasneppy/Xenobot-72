-- Phase 46 (Deeper Memory, Recognition & Transparency): opt-in room-life memory switch on
-- chat_presence and the (user_id, chat_id) lookup index of chat_member_memories used by the private
-- /memories inspector. The switch defaults to false (explicit opt-in); nothing is backfilled.

ALTER TABLE chat_presence ADD COLUMN IF NOT EXISTS room_memory_enabled BOOLEAN NOT NULL DEFAULT false;

CREATE INDEX IF NOT EXISTS idx_chat_member_memories_user ON chat_member_memories (user_id, chat_id);
