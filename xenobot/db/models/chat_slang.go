package models

import "time"

// The states of a slang proposal.
const (
	// SlangNew is a proposal waiting for an admin.
	SlangNew = "new"
	// SlangNever is a term an admin refused: it is never proposed again.
	SlangNever = "never"
)

// ChatSlangProposal is one word the lore writer suggested for a group (chat_slang_proposals). TermKey is the
// folded term, unique per chat. The row reaches no prompt, is read fresh, never cached and never part of
// backup or copy; a presence reset deletes it.
//
// No field carries a gorm default tag: the defaults live in the migration, and a Go zero value must
// always be writable.
type ChatSlangProposal struct {
	ID        int64     `gorm:"column:id;primaryKey;autoIncrement"`
	ChatID    int64     `gorm:"column:chat_id;not null;uniqueIndex:uk_chat_slang_proposals_term,priority:1"`
	Term      string    `gorm:"column:term;not null;size:40"`
	TermKey   string    `gorm:"column:term_key;not null;type:text;uniqueIndex:uk_chat_slang_proposals_term,priority:2"`
	Meaning   string    `gorm:"column:meaning;not null;size:160"`
	State     string    `gorm:"column:state;not null;size:5;check:chk_chat_slang_proposals_state,state IN ('new', 'never')"`
	CreatedAt time.Time `gorm:"column:created_at;not null"`
}

// TableName returns the migration's table name.
func (ChatSlangProposal) TableName() string {
	return "chat_slang_proposals"
}
