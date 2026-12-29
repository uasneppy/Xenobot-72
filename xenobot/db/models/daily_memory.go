package models

import "time"

// Kinds of a ChatDay row.
const (
	// ChatDayNotes is what the writer noted about a day that is still running.
	ChatDayNotes = "notes"
	// ChatDayDay is one closed day.
	ChatDayDay = "day"
	// ChatDayMonth is a folded calendar month.
	ChatDayMonth = "month"
	// ChatDayGone is a deleted day: it holds nothing and only stops the writer from writing that date again.
	ChatDayGone = "gone"
)

// Kinds of a ChatDayLink.
const (
	// ChatDayLinkAbout links a point to a member it is about.
	ChatDayLinkAbout = "a"
	// ChatDayLinkSource links a point to a member who wrote one of its source messages.
	ChatDayLinkSource = "s"
	// ChatDayLinkMessage links a point to one of its source messages.
	ChatDayLinkMessage = "m"
)

// States and next lines of a ChatPlan.
const (
	ChatPlanPending = "pending"
	ChatPlanActing  = "acting"
	ChatPlanBefore  = "before"
	ChatPlanAfter   = "after"
)

// ChatDay is one memory of a group (chat_days): the notes of a running day, a closed day, a folded month
// or a deleted day. Day is a local date (YYYY-MM-DD); Days is how many days the row stands for. No field
// carries a gorm default tag, so a Go 0 is always written. See xenobot/db/daymem.
type ChatDay struct {
	ID        int64     `gorm:"column:id;primaryKey;autoIncrement"`
	ChatID    int64     `gorm:"column:chat_id;not null;uniqueIndex:uk_chat_days_date,priority:1"`
	Kind      string    `gorm:"column:kind;size:8;not null;uniqueIndex:uk_chat_days_date,priority:2;check:chk_chat_days_kind,kind IN ('notes','day','month','gone')"`
	Day       string    `gorm:"column:day;size:10;not null;uniqueIndex:uk_chat_days_date,priority:3;check:chk_chat_days_day,length(day) = 10"`
	Days      int       `gorm:"column:days;not null;check:chk_chat_days_days,days >= 0"`
	Mood      string    `gorm:"column:mood;size:160;not null"`
	Messages  int       `gorm:"column:messages;not null;check:chk_chat_days_messages,messages >= 0"`
	LastLogID int64     `gorm:"column:last_log_id;not null"`
	CreatedAt time.Time `gorm:"column:created_at;not null"`
}

// TableName returns the migration's table name.
func (ChatDay) TableName() string { return "chat_days" }

// ChatDayPoint is one sentence of a ChatDay (chat_day_points).
type ChatDayPoint struct {
	ID      int64  `gorm:"column:id;primaryKey;autoIncrement"`
	ChatID  int64  `gorm:"column:chat_id;not null;index:idx_chat_day_points_day,priority:1"`
	DayID   int64  `gorm:"column:day_id;not null;index:idx_chat_day_points_day,priority:2"`
	Pos     int    `gorm:"column:pos;not null"`
	Text    string `gorm:"column:text;type:text;not null;check:chk_chat_day_points_text,length(text) BETWEEN 1 AND 200"`
	Own     bool   `gorm:"column:own;not null"`
	Fit     bool   `gorm:"column:fit;not null"`
	Offered bool   `gorm:"column:offered;not null"`
}

// TableName returns the migration's table name.
func (ChatDayPoint) TableName() string { return "chat_day_points" }

// ChatDayLink ties a point to a member or a message (chat_day_links).
type ChatDayLink struct {
	PointID int64  `gorm:"column:point_id;primaryKey;autoIncrement:false"`
	ChatID  int64  `gorm:"column:chat_id;not null;index:idx_chat_day_links_ref,priority:1"`
	Kind    string `gorm:"column:kind;size:1;primaryKey;index:idx_chat_day_links_ref,priority:2;check:chk_chat_day_links_kind,kind IN ('a','s','m')"`
	Ref     int64  `gorm:"column:ref;primaryKey;autoIncrement:false;index:idx_chat_day_links_ref,priority:3;index:idx_chat_day_links_about,where:kind = 'a'"`
}

// TableName returns the migration's table name.
func (ChatDayLink) TableName() string { return "chat_day_links" }

// ChatMemoryOptOut is a member who asked never to be written about in a group (chat_memory_optouts).
type ChatMemoryOptOut struct {
	ChatID    int64     `gorm:"column:chat_id;primaryKey;autoIncrement:false"`
	UserID    int64     `gorm:"column:user_id;primaryKey;autoIncrement:false"`
	CreatedAt time.Time `gorm:"column:created_at;not null"`
}

// TableName returns the migration's table name.
func (ChatMemoryOptOut) TableName() string { return "chat_memory_optouts" }

// ChatPlan is one open plan of a group (chat_plans): what, which day, when the next line is due. A worker
// claims a due row (state acting, ClaimToken, ClaimedAt) and takes or releases it by that token. See
// xenobot/db/groupplan.
type ChatPlan struct {
	ID         int64      `gorm:"column:id;primaryKey;autoIncrement"`
	ChatID     int64      `gorm:"column:chat_id;not null;index:idx_chat_plans_chat"`
	ThreadID   int64      `gorm:"column:thread_id;not null"`
	What       string     `gorm:"column:what;type:text;not null;check:chk_chat_plans_what,length(what) BETWEEN 3 AND 120"`
	OnDay      string     `gorm:"column:on_day;size:10;not null;check:chk_chat_plans_on_day,length(on_day) = 10"`
	AtTime     string     `gorm:"column:at_time;size:5;not null;check:chk_chat_plans_at_time,at_time = '' OR length(at_time) = 5"`
	SourceIDs  Int64Array `gorm:"column:source_ids;type:text;not null"`
	MsgIDs     Int64Array `gorm:"column:msg_ids;type:text;not null"`
	MadeAt     time.Time  `gorm:"column:made_at;not null"`
	Next       string     `gorm:"column:next;size:8;not null;check:chk_chat_plans_next,next IN ('before','after')"`
	DueAt      time.Time  `gorm:"column:due_at;not null;index:idx_chat_plans_due,where:state = 'pending'"`
	State      string     `gorm:"column:state;size:8;not null;check:chk_chat_plans_state,state IN ('pending','acting')"`
	ClaimToken string     `gorm:"column:claim_token;size:32;not null"`
	ClaimedAt  *time.Time `gorm:"column:claimed_at"`
	Attempts   int        `gorm:"column:attempts;not null;check:chk_chat_plans_attempts,attempts >= 0"`
}

// TableName returns the migration's table name.
func (ChatPlan) TableName() string { return "chat_plans" }
