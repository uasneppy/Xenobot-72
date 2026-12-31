package modules

import (
	"cmp"
	"context"
	"slices"
	"strconv"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/knowledgebase"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lorebook"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	db_reactions "github.com/uasneppy/Xenobot-72/xenobot/db/reactions"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// The audit functions of the list pages: a list row is an entry that is added or removed. Only what
// the list's own line shows is named; contents, reasons and keys are marked, never shown.

func init() {
	for page, read := range map[string]settingsAuditFunc{
		settingsPageBlacklist:  settingsAuditBlacklist,
		settingsPageFilters:    settingsAuditNames(func() settingsListReadFunc { return settingsFiltersRead }),
		settingsPageNotes:      settingsAuditNames(func() settingsListReadFunc { return settingsNotesRead }),
		settingsPageReasons:    settingsAuditNames(func() settingsListReadFunc { return settingsReasonsRead }),
		settingsPageReactions:  settingsAuditReactions,
		settingsPageTrusted:    settingsAuditNames(func() settingsListReadFunc { return settingsTrustedRead }),
		settingsPageLorebook:   settingsAuditLorebook,
		settingsPageKnowledge:  settingsAuditKnowledge,
		settingsPageProtection: settingsAuditProtection,
	} {
		settingsAudits[page] = read
	}
}

type settingsListReadFunc = func(ctx context.Context, chatID int64) ([]settingsListEntry, error)

func settingsAuditEntry(id int64, name string) settingsAuditLine {
	return settingsAuditLine{Key: "e" + strconv.FormatInt(id, 10), Name: name, Entry: true}
}

// settingsAuditByID sorts a list by row ID, so a post names entries in the order they were added.
func settingsAuditByID(entries []settingsListEntry) []settingsListEntry {
	entries = slices.Clone(entries)
	slices.SortFunc(entries, func(a, b settingsListEntry) int { return cmp.Compare(a.ID, b.ID) })
	return entries
}

// settingsAuditNames is a list whose entries are a word or a name, with nothing else the post may show.
// The reader is asked for at each call, because it is a variable a test can replace.
func settingsAuditNames(reader func() settingsListReadFunc) settingsAuditFunc {
	return func(ctx context.Context, _ logView, chat *gotgbot.Chat) ([]settingsAuditLine, error) {
		entries, err := reader()(ctx, chat.Id)
		if err != nil {
			return nil, err
		}
		entries = settingsAuditByID(entries)
		lines := make([]settingsAuditLine, 0, len(entries))
		for _, e := range entries {
			lines = append(lines, settingsAuditEntry(e.ID, e.shown()))
		}
		return lines, nil
	}
}

// settingsAuditCatch is the Blacklist page's Catch disguised words switch.
func settingsAuditCatch(ctx context.Context, v logView, chat *gotgbot.Chat) (settingsAuditLine, error) {
	on, err := settingsBlacklistCatchRead(ctx, chat.Id)
	return settingsAuditNamed(v, "catch", "settings_btn_bl_catch", v.onOff(on), i18n.TranslationParams{"state": ""}), err
}

// settingsAuditBlacklist is one action line for the whole list (Mixed when the words differ), the
// words and the switch.
func settingsAuditBlacklist(ctx context.Context, v logView, chat *gotgbot.Chat) ([]settingsAuditLine, error) {
	entries, err := settingsBlacklistRead(ctx, chat.Id)
	if err != nil {
		return nil, err
	}
	catch, err := settingsAuditCatch(ctx, v, chat)
	if err != nil {
		return nil, err
	}
	entries = settingsAuditByID(entries)
	lines := []settingsAuditLine{catch}
	// An empty list reads as Warn, the action a first word takes, so adding one changes no action.
	word := settingsBlacklistActionWord(v.Tr, "warn")
	if len(entries) > 0 {
		word = settingsText(v.Tr, "settings_bl_action_mixed")
		if action, secs, ok := settingsBlacklistUniformAction(entries); ok {
			word = settingsBlacklistEntryWord(v.Tr, action, secs)
		}
	}
	lines = append(lines, settingsAuditRow(v, "action", "settings_bl_action_line", "action", settingsAuditPlain(word)))
	for _, e := range entries {
		lines = append(lines, settingsAuditEntry(e.ID, e.shown()))
	}
	return lines, nil
}

// settingsAuditReactions is a keyword and its emoji per rule, the rule's options marked.
func settingsAuditReactions(ctx context.Context, _ logView, chat *gotgbot.Chat) ([]settingsAuditLine, error) {
	rows, err := db_reactions.ListReactionEntriesFresh(ctx, chat.Id)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(rows, func(a, b models.Reactions) int { return cmp.Compare(a.ID, b.ID) })
	lines := make([]settingsAuditLine, 0, len(rows))
	for _, row := range rows {
		line := settingsAuditEntry(int64(row.ID), row.Keyword) // #nosec G115 -- a database row ID
		line.Value = row.Emoji
		line.Mark = settingsAuditMark(row.WordBoundary, row.MatchCaption, row.ChancePct, row.CooldownSecs)
		lines = append(lines, line)
	}
	return lines, nil
}

// settingsAuditLorebook is the entry titles; everything else of an entry is marked.
func settingsAuditLorebook(ctx context.Context, _ logView, chat *gotgbot.Chat) ([]settingsAuditLine, error) {
	book, err := settingsLorebookGetFresh(ctx, chat.Id)
	if err != nil {
		return nil, err
	}
	entries := slices.Clone(book.Entries)
	slices.SortFunc(entries, func(a, b lorebook.Entry) int { return cmp.Compare(a.ID, b.ID) })
	lines := make([]settingsAuditLine, 0, len(entries))
	for _, e := range entries {
		line := settingsAuditEntry(e.ID, e.Title)
		e.UpdatedUnix = 0
		line.Mark = settingsAuditMark(e)
		lines = append(lines, line)
	}
	return lines, nil
}

// settingsAuditKnowledge is the number of documents: a typed document's title is its own first line.
func settingsAuditKnowledge(ctx context.Context, v logView, chat *gotgbot.Chat) ([]settingsAuditLine, error) {
	docs, err := settingsKnowledgeList(ctx, chat.Id)
	if err != nil {
		return nil, err
	}
	return []settingsAuditLine{settingsAuditRow(v, "count", "settings_kb_count", "n", strconv.Itoa(len(docs)),
		i18n.TranslationParams{"max": knowledgebase.MaxDocs})}, nil
}

// settingsAuditProtection is what "Turn on the recommended set" can write: the captcha, the flood
// limit, the newcomer rules and Catch disguised words.
func settingsAuditProtection(ctx context.Context, v logView, chat *gotgbot.Chat) ([]settingsAuditLine, error) {
	part := func(prefix string, read settingsAuditFunc) func(context.Context) ([]settingsAuditLine, error) {
		return func(ctx context.Context) ([]settingsAuditLine, error) {
			lines, err := read(ctx, v, chat)
			for i := range lines {
				lines[i].Key = prefix + lines[i].Key
			}
			return lines, err
		}
	}
	return settingsAuditCollect(ctx,
		part("c", settingsAuditCaptcha),
		part("f", settingsAuditAntiflood),
		part("nc", settingsAuditNewcomers),
		part("b", func(ctx context.Context, v logView, chat *gotgbot.Chat) ([]settingsAuditLine, error) {
			line, err := settingsAuditCatch(ctx, v, chat)
			return []settingsAuditLine{line}, err
		}),
	)
}
