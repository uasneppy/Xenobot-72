-- Corrections, practice and reports (Phase 53).
--
-- chat_mod_evidence keeps the text of a deleted message beside its moderation record until
-- expires_at; labelled rows are texts an admin marked, kept longer for the spam filter.
-- chat_spam_marks holds a group's "good" and "bad" message fingerprints. chat_reports and
-- chat_report_votes hold the report cards, one open report per reported message. None of
-- the four is read through the cache or goes into a backup, and none has a foreign key.
--
-- ai_spam_settings.practice and improve are off for every group: an older replica ignores
-- them and reads enabled, which practice mode stores as false.
-- report_chat_settings.ping_after is how many different people must report a message before
-- the admins are mentioned; 1 is today's behaviour.
--
-- All statements are idempotent.

CREATE TABLE IF NOT EXISTS chat_mod_evidence (
    record_id  BIGINT        PRIMARY KEY,
    chat_id    BIGINT        NOT NULL DEFAULT 0,
    text       VARCHAR(1000) NOT NULL DEFAULT '',
    media_id   VARCHAR(128)  NOT NULL DEFAULT '',
    thread_id  BIGINT        NOT NULL DEFAULT 0,
    labelled   BOOLEAN       NOT NULL DEFAULT FALSE,
    label      VARCHAR(4)    NOT NULL DEFAULT ''
        CONSTRAINT chk_chat_mod_evidence_label CHECK (label IN ('', 'good', 'bad')),
    language   VARCHAR(16)   NOT NULL DEFAULT '',
    expires_at TIMESTAMPTZ   NOT NULL,
    created_at TIMESTAMPTZ   NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_chat_mod_evidence_expires ON chat_mod_evidence (expires_at);

CREATE INDEX IF NOT EXISTS idx_chat_mod_evidence_chat ON chat_mod_evidence (chat_id);

CREATE INDEX IF NOT EXISTS idx_chat_mod_evidence_labelled ON chat_mod_evidence (record_id) WHERE labelled;

CREATE TABLE IF NOT EXISTS chat_spam_marks (
    chat_id     BIGINT      NOT NULL,
    fingerprint CHAR(32)    NOT NULL,
    verdict     VARCHAR(4)  NOT NULL
        CONSTRAINT chk_chat_spam_marks_verdict CHECK (verdict IN ('good', 'bad')),
    marked_by   BIGINT      NOT NULL DEFAULT 0,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (chat_id, fingerprint)
);

CREATE INDEX IF NOT EXISTS idx_chat_spam_marks_created ON chat_spam_marks (created_at);

CREATE TABLE IF NOT EXISTS chat_reports (
    id              BIGSERIAL   PRIMARY KEY,
    chat_id         BIGINT      NOT NULL DEFAULT 0,
    message_id      BIGINT      NOT NULL DEFAULT 0,
    target_id       BIGINT      NOT NULL DEFAULT 0,
    card_message_id BIGINT      NOT NULL DEFAULT 0,
    state           VARCHAR(8)  NOT NULL DEFAULT 'open'
        CONSTRAINT chk_chat_reports_state CHECK (state IN ('open', 'closed')),
    pinged_at       TIMESTAMPTZ,
    actions         TEXT        NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    closed_at       TIMESTAMPTZ
);

CREATE UNIQUE INDEX IF NOT EXISTS uk_chat_reports_open ON chat_reports (chat_id, message_id) WHERE state = 'open';

CREATE INDEX IF NOT EXISTS idx_chat_reports_card ON chat_reports (chat_id, card_message_id);

CREATE INDEX IF NOT EXISTS idx_chat_reports_closed ON chat_reports (closed_at) WHERE state = 'closed';

CREATE TABLE IF NOT EXISTS chat_report_votes (
    report_id  BIGINT      NOT NULL,
    user_id    BIGINT      NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (report_id, user_id)
);

ALTER TABLE ai_spam_settings ADD COLUMN IF NOT EXISTS practice BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE ai_spam_settings ADD COLUMN IF NOT EXISTS improve BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE report_chat_settings ADD COLUMN IF NOT EXISTS ping_after SMALLINT NOT NULL DEFAULT 1
    CONSTRAINT chk_report_chat_settings_ping_after CHECK (ping_after BETWEEN 1 AND 5);
