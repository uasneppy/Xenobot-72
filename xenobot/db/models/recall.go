package models

import "time"

// ChatRecallChunk is one chunk of a group's logged messages with its embedding
// (chat_recall_chunks, Phase 50). Read fresh, never cached, never exported or copied.
// MsgIDs and UserIDs are JSON text through Int64Array; Embedding is the packed Vector.
type ChatRecallChunk struct {
	ID         int64      `gorm:"column:id;primaryKey;autoIncrement" json:"-"`
	ChatID     int64      `gorm:"column:chat_id;not null;uniqueIndex:uk_chat_recall_chunks_range,priority:1;index:idx_chat_recall_chunks_chat_id,priority:1" json:"-"`
	ThreadID   int64      `gorm:"column:thread_id;not null;uniqueIndex:uk_chat_recall_chunks_range,priority:2" json:"-"`
	FirstMsgID int64      `gorm:"column:first_msg_id;not null;uniqueIndex:uk_chat_recall_chunks_range,priority:3" json:"-"`
	LastMsgID  int64      `gorm:"column:last_msg_id;not null;uniqueIndex:uk_chat_recall_chunks_range,priority:4" json:"-"`
	MsgIDs     Int64Array `gorm:"column:msg_ids;not null;type:text" json:"msg_ids"`
	UserIDs    Int64Array `gorm:"column:user_ids;not null;type:text" json:"user_ids"`
	Text       string     `gorm:"column:text;not null;type:text;check:chk_chat_recall_chunks_text,length(text) <= 1200" json:"text"`
	Embedding  Vector     `gorm:"column:embedding;not null;type:bytea" json:"-"`
	CreatedAt  time.Time  `gorm:"column:created_at;not null" json:"-"`
}

// TableName returns the migration's table name.
func (ChatRecallChunk) TableName() string {
	return "chat_recall_chunks"
}

// ChatKBDoc is one knowledge-base document of a group (chat_kb_docs, Phase 50). The document
// text itself is never stored whole; only its chunks are (chat_kb_chunks).
type ChatKBDoc struct {
	ID        int64     `gorm:"column:id;primaryKey;autoIncrement" json:"-"`
	ChatID    int64     `gorm:"column:chat_id;not null;index:idx_chat_kb_docs_chat_id" json:"-"`
	Title     string    `gorm:"column:title;size:40;not null;check:chk_chat_kb_docs_title,length(title) BETWEEN 1 AND 40" json:"title"`
	Bytes     int       `gorm:"column:bytes;not null;check:chk_chat_kb_docs_bytes,bytes BETWEEN 1 AND 204800" json:"bytes"`
	AddedBy   int64     `gorm:"column:added_by;not null" json:"-"`
	CreatedAt time.Time `gorm:"column:created_at;not null" json:"-"`
}

// TableName returns the migration's table name.
func (ChatKBDoc) TableName() string {
	return "chat_kb_docs"
}

// ChatKBChunk is one text chunk of a knowledge document with its embedding
// (chat_kb_chunks, Phase 50). Descending/ascending order inside a document is by Seq.
type ChatKBChunk struct {
	ID        int64  `gorm:"column:id;primaryKey;autoIncrement" json:"-"`
	ChatID    int64  `gorm:"column:chat_id;not null;index:idx_chat_kb_chunks_chat_doc,priority:1" json:"-"`
	DocID     int64  `gorm:"column:doc_id;not null;index:idx_chat_kb_chunks_chat_doc,priority:2" json:"-"`
	Seq       int    `gorm:"column:seq;not null" json:"seq"`
	Text      string `gorm:"column:text;not null;type:text;check:chk_chat_kb_chunks_text,length(text) <= 2000" json:"text"`
	Embedding Vector `gorm:"column:embedding;not null;type:bytea" json:"-"`
}

// TableName returns the migration's table name.
func (ChatKBChunk) TableName() string {
	return "chat_kb_chunks"
}
