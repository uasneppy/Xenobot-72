-- AI usage (Phase 55).
--
-- ai_usage_daily counts the provider calls and tokens of each AI feature (lane) per group, provider
-- and UTC day. chat_id 0 holds calls that belong to no group. The bot adds to a row once a minute
-- and the hourly upkeep deletes days older than 90 days. input_tokens is the whole prompt, cached
-- parts included; output_tokens includes billed thinking.
--
-- There is no foreign key on the chat, so a row can be written for a chat not known there. The
-- statement is idempotent.

CREATE TABLE IF NOT EXISTS ai_usage_daily (
    chat_id BIGINT NOT NULL,
    day DATE NOT NULL,
    lane TEXT NOT NULL,
    provider TEXT NOT NULL,
    calls BIGINT NOT NULL DEFAULT 0,
    input_tokens BIGINT NOT NULL DEFAULT 0,
    output_tokens BIGINT NOT NULL DEFAULT 0,
    cache_read_tokens BIGINT NOT NULL DEFAULT 0,
    cache_write_tokens BIGINT NOT NULL DEFAULT 0,
    CONSTRAINT pk_ai_usage_daily PRIMARY KEY (chat_id, day, lane, provider)
);

CREATE INDEX IF NOT EXISTS idx_ai_usage_daily_day ON ai_usage_daily (day);
