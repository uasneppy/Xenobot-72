package models

// ChatAIUsage is one group's AI calls and tokens of one feature, provider and UTC day. Day is
// "2006-01-02" text in Go and a DATE in PostgreSQL. No count has a default tag, so a zero is written.
type ChatAIUsage struct {
	ChatID           int64  `gorm:"column:chat_id;primaryKey;autoIncrement:false"`
	Day              string `gorm:"column:day;type:date;primaryKey;index:idx_ai_usage_daily_day"`
	Lane             string `gorm:"column:lane;primaryKey"`
	Provider         string `gorm:"column:provider;primaryKey"`
	Calls            int64  `gorm:"column:calls;not null"`
	InputTokens      int64  `gorm:"column:input_tokens;not null"`
	OutputTokens     int64  `gorm:"column:output_tokens;not null"`
	CacheReadTokens  int64  `gorm:"column:cache_read_tokens;not null"`
	CacheWriteTokens int64  `gorm:"column:cache_write_tokens;not null"`
}

func (ChatAIUsage) TableName() string {
	return "ai_usage_daily"
}
