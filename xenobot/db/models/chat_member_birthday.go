package models

// ChatMemberBirthday is one member's birthday in one chat (chat_member_birthdays, Phase 47): a month, a
// day, the last year the member was greeted and the moment the date was saved, and nothing else. There is
// no year of birth or name, so a stored row can never say how old anybody is; the moment of saving only
// lets the greeting compare it with the member's forget marker. The key is (chat, member), every statement is
// scoped by both, and the table is read only through fresh queries, never cached, and never exported,
// imported or copied. A date that does not exist (02-30) is refused in Go and by the migration's
// chk_chat_member_birthdays_date, which the GORM tags below do not repeat (the CASE check lives in the
// migration only).
//
// No field carries a gorm default tag: LastGreetedYear and SetUnix must be writable as a Go 0.
type ChatMemberBirthday struct {
	ChatID          int64 `gorm:"column:chat_id;primaryKey;autoIncrement:false;index:idx_chat_member_birthdays_day,priority:1"`
	UserID          int64 `gorm:"column:user_id;primaryKey;autoIncrement:false"`
	BirthMonth      int16 `gorm:"column:birth_month;not null;index:idx_chat_member_birthdays_day,priority:2;check:chk_chat_member_birthdays_month,birth_month BETWEEN 1 AND 12"`
	BirthDay        int16 `gorm:"column:birth_day;not null;index:idx_chat_member_birthdays_day,priority:3;check:chk_chat_member_birthdays_day,birth_day BETWEEN 1 AND 31"`
	LastGreetedYear int   `gorm:"column:last_greeted_year;not null;check:chk_chat_member_birthdays_greeted,last_greeted_year >= 0"`
	SetUnix         int64 `gorm:"column:set_unix;not null"`
}

// TableName returns the migration's table name.
func (ChatMemberBirthday) TableName() string {
	return "chat_member_birthdays"
}
