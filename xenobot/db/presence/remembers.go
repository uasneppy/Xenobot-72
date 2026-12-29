package presence

import "context"

// SetLoreEnabled writes lore_enabled with a column-targeted upsert and drops the cache key. It turns the
// group's shared lore on or off and never touches another column.
func SetLoreEnabled(ctx context.Context, chatID int64, on bool, by int64) error {
	row := defaultRow(chatID, by)
	row.LoreEnabled = on
	return upsertColumns(ctx, row, []string{"lore_enabled"})
}

// SetFollowupsEnabled writes followups_enabled with a column-targeted upsert and drops the cache key. It
// turns dated follow-ups on or off and never touches another column.
func SetFollowupsEnabled(ctx context.Context, chatID int64, on bool, by int64) error {
	row := defaultRow(chatID, by)
	row.FollowupsEnabled = on
	return upsertColumns(ctx, row, []string{"followups_enabled"})
}

// SetSummariesEnabled writes summaries_enabled with a column-targeted upsert and drops the cache key.
func SetSummariesEnabled(ctx context.Context, chatID int64, on bool, by int64) error {
	row := defaultRow(chatID, by)
	row.SummariesEnabled = on
	return upsertColumns(ctx, row, []string{"summaries_enabled"})
}

// SetSlangEnabled writes slang_enabled with a column-targeted upsert and drops the cache key.
func SetSlangEnabled(ctx context.Context, chatID int64, on bool, by int64) error {
	row := defaultRow(chatID, by)
	row.SlangEnabled = on
	return upsertColumns(ctx, row, []string{"slang_enabled"})
}

// SetPlansEnabled writes plans_enabled with a column-targeted upsert and drops the cache key.
func SetPlansEnabled(ctx context.Context, chatID int64, on bool, by int64) error {
	row := defaultRow(chatID, by)
	row.PlansEnabled = on
	return upsertColumns(ctx, row, []string{"plans_enabled"})
}

// SetRitualMemory writes ritual_memory with a column-targeted upsert and drops the cache key.
func SetRitualMemory(ctx context.Context, chatID int64, on bool, by int64) error {
	row := defaultRow(chatID, by)
	row.RitualMemory = on
	return upsertColumns(ctx, row, []string{"ritual_memory"})
}
