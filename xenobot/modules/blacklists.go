package modules

import (
	"context"
	"errors"
	"fmt"
	"html"
	"slices"
	"strings"
	"unicode"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/callbackquery"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/message"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/blacklists"
	"github.com/uasneppy/Xenobot-72/xenobot/db/eventmsg"
	"github.com/uasneppy/Xenobot-72/xenobot/db/filteropts"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/keyword_matcher"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lookalike"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/tracing"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/wordmatch"
)

var blacklistsModule = moduleStruct{
	moduleName:   "Blacklists",
	handlerGroup: 7,
}

// filterOptionsLookup reads the group's filter switches for the watcher, a variable so a test can
// make it fail.
var filterOptionsLookup = filteropts.Get

// blacklistWordPreviewRunes is how many code points of a too-long word its refusal shows.
const blacklistWordPreviewRunes = 20

// blacklistActionValues are the actions /blacklistaction accepts, and so the actions the
// menu may write, with seconds 0. The forward blocklist shares this vocabulary
// (TestForwardBlockVocabulary), so the timed actions are not in it.
var blacklistActionValues = []string{"mute", "kick", "warn", "ban", "none"}

// blacklistTimedActions are the timed actions (Phase 26, D-09): written for every word only with a
// duration of punishMinSecs to punishMaxSecs, and inert when stored with none.
var blacklistTimedActions = []string{"tban", "tmute"}

// blacklistWriteSeams are the repository writes the apply functions call, a variable so a
// test can make one fail.
type blacklistWriteSeams struct {
	// Add stores one entry with the action and its seconds (0 for a plain action).
	Add    func(ctx context.Context, chatID int64, entry wordmatch.Entry, action string, secs int) error
	Remove func(ctx context.Context, chatID int64, word string) error
	// RemoveByID deletes one row by ID only when it belongs to the chat and returns its entry.
	RemoveByID func(ctx context.Context, chatID, id int64) (entry wordmatch.Entry, removed bool, err error)
	// SetAction sets the action and its seconds of every word of the chat.
	SetAction func(ctx context.Context, chatID int64, action string, secs int) (int64, error)
	// CatchDisguised writes the Catch disguised words switch.
	CatchDisguised func(ctx context.Context, chatID int64, on bool, by int64) error
}

// blacklistWrites is the one place the blacklist commands and the settings menu reach the
// repository's writes through.
var blacklistWrites = blacklistWriteSeams{
	Add:        blacklists.AddBlacklistEntryContext,
	Remove:     blacklists.RemoveBlacklistContext,
	RemoveByID: blacklists.RemoveBlacklistByID,
	SetAction:  blacklists.SetBlacklistActionTimedContext,

	CatchDisguised: filteropts.SetCatchDisguised,
}

// blacklistAddOutcome is what applyBlacklistAdd did overall; its zero value is applied.
type blacklistAddOutcome int

const (
	// blacklistAdded means at least one word was stored.
	blacklistAdded blacklistAddOutcome = iota
	// blacklistNothingAdded means every word was already listed or refused.
	blacklistNothingAdded
	// blacklistAddSaveFailed means no word was stored and at least one write failed.
	blacklistAddSaveFailed
)

// blacklistAddResult is what applyBlacklistAdd returns for the caller to word.
type blacklistAddResult struct {
	Outcome blacklistAddOutcome
	// Added are the stored entries as the list shows them (the caller escapes them).
	Added []string
	// Already are the entries whose letters were already listed, shown as they were typed.
	Already []string
	// TooLong are the previews of the words over the length limit, as the command shows them.
	TooLong []string
	// TooBroad are the words refused because one common character would match almost every
	// message (keywordTooBroad) or because nothing but stars and quotes was typed, as typed.
	TooBroad []string
	// Failed counts the words whose write failed.
	Failed int
	// OverLimit counts the words refused because the chat holds blacklists.MaxWords already.
	OverLimit int
}

// blacklistRemoveResult is what applyBlacklistRemove returns.
type blacklistRemoveResult struct {
	// Removed are the stored words that were deleted, in the order given.
	Removed []string
	// Failed counts the words whose delete failed.
	Failed int
}

// blacklistRemoveByIDOutcome is what applyBlacklistRemoveByID did; its zero value is removed.
type blacklistRemoveByIDOutcome int

const (
	// blacklistRemovedByID means the chat's row was deleted.
	blacklistRemovedByID blacklistRemoveByIDOutcome = iota
	// blacklistRemoveGone means no row of this chat has the ID: already removed, never
	// existed or another chat's row, which are all one answer.
	blacklistRemoveGone
	// blacklistRemoveByIDSaveFailed means the delete failed.
	blacklistRemoveByIDSaveFailed
)

// blacklistRemoveByIDResult is what applyBlacklistRemoveByID returns.
type blacklistRemoveByIDResult struct {
	Outcome blacklistRemoveByIDOutcome
	// Entry is the entry of the deleted row, for the caller's notice.
	Entry wordmatch.Entry
	// Err is the repository error of a failed delete, for the caller's own handling.
	Err error
}

// blacklistActionOutcome is what applyBlacklistAction did; its zero value is applied.
type blacklistActionOutcome int

const (
	// blacklistActionApplied means every word of the chat now has the action.
	blacklistActionApplied blacklistActionOutcome = iota
	// blacklistActionNoWords means the update succeeded and matched no row because the chat
	// has no words; the command still answers its success text (research C-02).
	blacklistActionNoWords
	// blacklistActionUnknown means the action is not one of blacklistActionValues and not a
	// timed action with a duration (a timed action with seconds 0 is unknown, the pinned reply);
	// nothing was written.
	blacklistActionUnknown
	// blacklistActionSaveFailed means the update failed.
	blacklistActionSaveFailed
	// blacklistActionBadDuration means a timed action came with a duration outside
	// punishMinSecs to punishMaxSecs (a word that is not a duration reads as -1); nothing was
	// written.
	blacklistActionBadDuration
)

// blacklistActionResult is what applyBlacklistAction returns.
type blacklistActionResult struct {
	Outcome blacklistActionOutcome
	// Rows is how many words the update matched.
	Rows int64
	// Err is the repository error of a failed update, for the caller's own handling.
	Err error
}

// blacklistEntryOf is how a stored row matches. A word an old import stored in upper case or with runs of
// white space is read as a new one would be stored.
func blacklistEntryOf(row *models.BlacklistSettings) wordmatch.Entry {
	return wordmatch.Entry{Word: strings.ToLower(wordmatch.Collapse(row.Word)), Mode: row.MatchMode}
}

// blacklistShown is a stored row as the lists and the records show it, and as it can be typed again: a word
// that matches anywhere as *word*.
func blacklistShown(row models.BlacklistSettings) string {
	return wordmatch.Entry{Word: row.Word, Mode: row.MatchMode}.Shown()
}

// blacklistWords are the letters of every stored entry, in the order of the rows.
func blacklistWords(rows models.BlacklistSettingsSlice) []string {
	words := make([]string, 0, len(rows))
	for _, row := range rows {
		words = append(words, blacklistEntryOf(row).Word)
	}
	return words
}

// blacklistSortWords splits typed entries into those within the length limit and the previews
// of those over it (the first 20 code points and an ellipsis when longer than that). Stars and quotes
// do not count.
func blacklistSortWords(words []string) (valid, tooLong []string) {
	valid = make([]string, 0, len(words))
	for _, word := range words {
		runes := []rune(wordmatch.Parse(word).Word)
		if len(runes) <= listKeywordMaxRunes {
			valid = append(valid, word)
			continue
		}
		preview := string(runes)
		if len(runes) > blacklistWordPreviewRunes {
			preview = string(runes[:blacklistWordPreviewRunes]) + "..."
		}
		tooLong = append(tooLong, preview)
	}
	return valid, tooLong
}

// blacklistSharedAction is the action and the seconds a new word takes (A19-3, extended by Phase
// 26 D-21): the ones every word of the chat already has when the action is one of
// blacklistActionValues (with seconds 0) or an effective timed action, else warn and 0 (a chat with
// no words, mixed actions or seconds, a timed action stored with no duration, or a stored value the
// commands never write).
func blacklistSharedAction(existing models.BlacklistSettingsSlice) (string, int) {
	shared, secs, seen := "", 0, false
	for _, row := range existing {
		if row == nil {
			continue
		}
		if seen && (row.Action != shared || row.ActionSecs != secs) {
			return "warn", 0
		}
		shared, secs, seen = row.Action, row.ActionSecs, true
	}
	switch {
	case slices.Contains(blacklistActionValues, shared) && secs == 0:
		return shared, 0
	case slices.Contains(blacklistTimedActions, shared) && autoActionEffective(shared, secs):
		return shared, secs
	}
	return "warn", 0
}

// blacklistShownAction is how the commands show an action: an effective timed action as the action
// and the short duration ("tmute 2h"), anything else as stored.
func blacklistShownAction(action string, secs int) string {
	if slices.Contains(blacklistTimedActions, action) && autoActionEffective(action, secs) {
		return action + " " + punishDurationShort(secs)
	}
	return action
}

// applyBlacklistAdd stores the typed entries (words, words with stars and phrases in quotes, as
// wordmatch.Split cuts them) for the chat, each with the action and the seconds the chat's words share
// (blacklistSharedAction), and reports which were added, already listed, too long, too broad or failed.
// The same letters are one entry, whatever its edges. existing is the caller's read of the chat's words.
// It judges no person's rights and logs the chat ID and the error only, never a word.
func applyBlacklistAdd(ctx context.Context, chatID int64, words []string, existing models.BlacklistSettingsSlice) blacklistAddResult {
	valid, tooLong := blacklistSortWords(words)
	result := blacklistAddResult{TooLong: tooLong}
	action, secs := blacklistSharedAction(existing)
	seen := make(map[string]struct{}, len(existing)+len(valid))
	for _, word := range blacklistWords(existing) {
		seen[word] = struct{}{}
	}
	for _, typed := range valid {
		entry := wordmatch.Parse(typed)
		if keywordTooBroad(entry.Word) {
			result.TooBroad = append(result.TooBroad, typed)
			continue
		}
		if _, exists := seen[entry.Word]; exists {
			result.Already = append(result.Already, entry.Shown())
			continue
		}
		if len(seen) >= blacklists.MaxWords {
			result.OverLimit++
			continue
		}
		if err := blacklistWrites.Add(ctx, chatID, entry, action, secs); err != nil {
			log.WithFields(log.Fields{
				"chatId": chatID,
				"error":  err,
			}).Error("[Blacklists] Failed to add a blacklist word")
			result.Failed++
			continue
		}
		seen[entry.Word] = struct{}{}
		result.Added = append(result.Added, entry.Shown())
	}
	switch {
	case len(result.Added) > 0:
		result.Outcome = blacklistAdded
	case result.Failed > 0:
		result.Outcome = blacklistAddSaveFailed
	default:
		result.Outcome = blacklistNothingAdded
	}
	return result
}

// blacklistListedWord finds the stored word a typed entry names: by its letters, with or without stars and
// quotes. A star or a quote typed before they meant anything is part of its stored word, so what the list
// shows for such a word (a star added at each end) and the text exactly as typed name it too.
func blacklistListedWord(typed string, existing []string) (string, bool) {
	typed = strings.ToLower(typed)
	names := []string{wordmatch.Parse(typed).Word, typed}
	if inner, ok := strings.CutPrefix(typed, "*"); ok {
		if inner, ok = strings.CutSuffix(inner, "*"); ok {
			names = append([]string{inner}, names...)
		}
	}
	for _, name := range names {
		if slices.Contains(existing, name) {
			return name, true
		}
	}
	return "", false
}

// applyBlacklistRemove deletes the stored word of each typed entry that is in existing (the caller's
// read of the chat's words, blacklistListedWord) and reports the ones that went and how many deletes
// failed. It logs the chat ID and the error only, never a word.
func applyBlacklistRemove(ctx context.Context, chatID int64, words, existing []string) blacklistRemoveResult {
	var result blacklistRemoveResult
	for _, typed := range words {
		word, listed := blacklistListedWord(typed, existing)
		if !listed {
			continue
		}
		if err := blacklistWrites.Remove(ctx, chatID, word); err != nil {
			log.WithFields(log.Fields{
				"chatId": chatID,
				"error":  err,
			}).Error("[Blacklists] Failed to remove a blacklist word")
			result.Failed++
			continue
		}
		result.Removed = append(result.Removed, word)
	}
	return result
}

// applyBlacklistRemoveByID deletes one word by its row ID, only when the row belongs to the
// chat, so an ID of another chat deletes nothing. It judges no person's rights and logs the
// chat ID and the error only, never the word.
func applyBlacklistRemoveByID(ctx context.Context, chatID, id int64) blacklistRemoveByIDResult {
	entry, removed, err := blacklistWrites.RemoveByID(ctx, chatID, id)
	if err != nil {
		log.WithFields(log.Fields{
			"chatId": chatID,
			"error":  err,
		}).Error("[Blacklists] Failed to remove a blacklist word by ID")
		return blacklistRemoveByIDResult{Outcome: blacklistRemoveByIDSaveFailed, Err: err}
	}
	if !removed {
		return blacklistRemoveByIDResult{Outcome: blacklistRemoveGone}
	}
	return blacklistRemoveByIDResult{Outcome: blacklistRemovedByID, Entry: entry}
}

// applyBlacklistAction sets the action and its seconds of every word of the chat (D-09). The
// caller lower-cases the action. A value of blacklistActionValues stores seconds 0 (it clears a
// duration); a timed action (tban, tmute) with seconds 0 is blacklistActionUnknown and one with
// seconds outside punishMinSecs to punishMaxSecs is blacklistActionBadDuration, both writing
// nothing; a valid timed action stores both columns in one update; anything else writes nothing. A
// chat with no words is blacklistActionNoWords, which /blacklistaction answers like a success. It
// judges no person's rights and logs the chat ID and the error only.
func applyBlacklistAction(ctx context.Context, chatID int64, action string, secs int) blacklistActionResult {
	switch {
	case slices.Contains(blacklistActionValues, action):
		secs = 0
	case slices.Contains(blacklistTimedActions, action) && secs == 0:
		return blacklistActionResult{Outcome: blacklistActionUnknown}
	case slices.Contains(blacklistTimedActions, action) && !punishDurationValid(secs):
		return blacklistActionResult{Outcome: blacklistActionBadDuration}
	case !slices.Contains(blacklistTimedActions, action):
		return blacklistActionResult{Outcome: blacklistActionUnknown}
	}
	rows, err := blacklistWrites.SetAction(ctx, chatID, action, secs)
	if err != nil {
		log.WithFields(log.Fields{
			"chatId": chatID,
			"error":  escalationErrClass(err),
		}).Error("[Blacklists] Failed to persist blacklist action")
		return blacklistActionResult{Outcome: blacklistActionSaveFailed, Err: err}
	}
	if rows == 0 {
		return blacklistActionResult{Outcome: blacklistActionNoWords}
	}
	return blacklistActionResult{Outcome: blacklistActionApplied, Rows: rows}
}

// applyCatchDisguised turns the Catch disguised words switch of the chat on or off, the one write
// path of the switch. It judges no person's rights and logs the chat ID and the error only.
func applyCatchDisguised(ctx context.Context, chatID int64, on bool, by int64) error {
	err := blacklistWrites.CatchDisguised(ctx, chatID, on, by)
	if err != nil {
		log.WithFields(log.Fields{
			"chatId": chatID,
			"error":  escalationErrClass(err),
		}).Error("[Blacklists] Failed to persist the disguised words switch")
	}
	return err
}

// blacklistOptionsWarnGate lets one Warn line per chat per hour through for an unreadable option.
var blacklistOptionsWarnGate = memberDeleteWarnGate{label: "the filter options log"}

// blacklistReasonMax is the most characters of a stored reason a notice or a record shows.
const blacklistReasonMax = 500

// blacklistFillReason puts the word in the place a stored reason leaves for it ("%s"). A reason can
// come from an imported backup, so it is never used as a format: a width in it could ask for a text
// of any size.
func blacklistFillReason(reason, word string) string {
	if runes := []rune(reason); len(runes) > blacklistReasonMax {
		reason = string(runes[:blacklistReasonMax])
	}
	return strings.Replace(reason, "%s", word, 1)
}

// blacklistMatch returns the first entry that really stands in text, nil for none: one scan finds the
// words that occur in it, and each is then asked at every place it occurs whether its closed edges hold.
func blacklistMatch(chatID int64, text string, rows models.BlacklistSettingsSlice) *models.BlacklistSettings {
	matcher := keyword_matcher.GetNamedCache("blacklists").GetOrCreateMatcher(chatID, blacklistWords(rows))
	for _, view := range wordmatch.Views(strings.ToLower(text)) {
		for _, word := range matcher.Matches(view) {
			for _, row := range rows {
				if entry := blacklistEntryOf(row); entry.Word == word && entry.In(view) {
					return row
				}
			}
		}
	}
	return nil
}

// blacklistDisguisedMatch is the watcher's second look at a text no entry stands in: with the group's
// Catch disguised words switch on, the first entry that stands over a word written with look-alike
// letters (lookalike.Fold), its closed edges asked on the folded text. The switch is read and the stored
// words are folded only for a text that has such a word. A switch that cannot be read is off.
func blacklistDisguisedMatch(ctx context.Context, chatID int64, text string, rows models.BlacklistSettingsSlice) *models.BlacklistSettings {
	var views []lookalike.Folded
	for _, view := range wordmatch.Views(text) {
		if folded := lookalike.Fold(view); folded.HasDisguise() {
			views = append(views, folded)
		}
	}
	if len(views) == 0 {
		return nil
	}
	options, err := filterOptionsLookup(ctx, chatID)
	if err != nil {
		if blacklistOptionsWarnGate.allow(chatID, punishNow()) {
			log.WithFields(log.Fields{
				"chatId": chatID,
				"error":  escalationErrClass(err),
			}).Warn("[Blacklists] Failed to read the filter options")
		}
		return nil
	}
	if !options.CatchDisguised {
		return nil
	}
	for _, row := range rows {
		entry := blacklistEntryOf(row)
		word := lookalike.Fold(entry.Word).Text()
		fits := entry.Fitter()
		if slices.ContainsFunc(views, func(v lookalike.Folded) bool { return v.ContainsWhere(word, fits) }) {
			return row
		}
	}
	return nil
}

func (m moduleStruct) addBlacklist(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	connectedChat := chat_status.IsUserConnected(b, ctx, true, true)
	if connectedChat == nil {
		return ext.EndGroups
	}
	chat := connectedChat
	user := chat_status.RequireUser(b, ctx)
	if user == nil {
		return ext.EndGroups
	}
	// Quotes hold a phrase together, so the text is read as typed and not by its fields.
	entries := wordmatch.Split(chatCommandArgument(msg.GetRawText()))
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))

	var text string

	if !chat_status.IsUserAdmin(b, chat.Id, user.Id) {
		return ext.EndGroups
	}
	if !chat_status.IsBotAdmin(b, ctx, chat) {
		return ext.EndGroups
	}
	if !chat_status.CanUserRestrict(b, ctx, chat, user.Id) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_restrict_cmd_error", "chat_status_restrict_button_error")
		return ext.EndGroups
	}
	if !chat_status.CanBotRestrict(b, ctx, chat) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_bot_restrict_group_error", "chat_status_bot_restrict_error")
		return ext.EndGroups
	}

	if len(entries) == 0 {
		text, _ := tr.GetString(strings.ToLower(m.moduleName) + "_blacklist_give_bl_word")
		_, err := msg.Reply(b, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return err
		}
		return ext.EndGroups
	} else {
		updateCtx := tracing.UpdateContext(ctx)
		existing := blacklists.GetBlacklistSettingsContext(updateCtx, chat.Id)
		defer commandAudit(b, ctx, chat, settingsPageBlacklist).done()
		result := applyBlacklistAdd(updateCtx, chat.Id, entries, existing)

		if len(result.TooLong) > 0 {
			escaped := make([]string, 0, len(result.TooLong))
			for _, word := range result.TooLong {
				escaped = append(escaped, html.EscapeString(word))
			}
			text, _ := tr.GetString(strings.ToLower(m.moduleName) + "_blacklist_word_too_long")
			_, err := msg.Reply(b, fmt.Sprintf(text, strings.Join(escaped, ", ")), formatting.Shtml())
			if err != nil {
				log.Error(err)
			}
		}
		if len(result.TooBroad) > 0 {
			escaped := make([]string, 0, len(result.TooBroad))
			for _, word := range result.TooBroad {
				escaped = append(escaped, html.EscapeString(word))
			}
			text, _ := tr.GetString(strings.ToLower(m.moduleName) + "_blacklist_word_too_broad")
			_, err := msg.Reply(b, fmt.Sprintf(text, strings.Join(escaped, ", ")), formatting.Shtml())
			if err != nil {
				log.Error(err)
			}
		}
		if result.OverLimit > 0 {
			limitText, _ := tr.GetString("blacklists_blacklist_word_limit", i18n.TranslationParams{
				"n": result.OverLimit, "max": blacklists.MaxWords,
			})
			if _, err := msg.Reply(b, limitText, formatting.Shtml()); err != nil {
				log.Error(err)
			}
		}
		if len(result.Added) == 0 && len(result.Already) == 0 && result.Failed == 0 {
			return ext.EndGroups
		}

		if len(result.Already) >= 1 {
			escaped := make([]string, 0, len(result.Already))
			for _, word := range result.Already {
				escaped = append(escaped, html.EscapeString(word))
			}
			temp, _ := tr.GetString(strings.ToLower(m.moduleName) + "_blacklist_already_blacklisted")
			text += temp + fmt.Sprintf("\n - %s\n\n", strings.Join(escaped, "\n - "))
		}
		if len(result.Added) >= 1 {
			newBlacklist := make([]string, 0, len(result.Added))
			for _, word := range result.Added {
				newBlacklist = append(newBlacklist, fmt.Sprintf("<code>%s</code>", html.EscapeString(word)))
			}
			temp, _ := tr.GetString(strings.ToLower(m.moduleName) + "_blacklist_added_bl")
			text += temp + fmt.Sprintf("\n - %s\n\n", strings.Join(newBlacklist, "\n - "))
		}
		if result.Failed > 0 {
			temp, _ := tr.GetString("common_settings_save_failed")
			text += temp
		}

		_, err := msg.Reply(b, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return err
		}
	}

	return ext.EndGroups
}

func (m moduleStruct) removeBlacklist(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	connectedChat := chat_status.IsUserConnected(b, ctx, true, true)
	if connectedChat == nil {
		return ext.EndGroups
	}
	chat := connectedChat
	user := chat_status.RequireUser(b, ctx)
	if user == nil {
		return ext.EndGroups
	}
	entries := wordmatch.Split(chatCommandArgument(msg.GetRawText()))
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))

	if !chat_status.IsUserAdmin(b, chat.Id, user.Id) {
		return ext.EndGroups
	}
	if !chat_status.IsBotAdmin(b, ctx, chat) {
		return ext.EndGroups
	}
	if !chat_status.CanUserRestrict(b, ctx, chat, user.Id) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_restrict_cmd_error", "chat_status_restrict_button_error")
		return ext.EndGroups
	}
	if !chat_status.CanBotRestrict(b, ctx, chat) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_bot_restrict_group_error", "chat_status_bot_restrict_error")
		return ext.EndGroups
	}

	if len(entries) == 0 {
		text, _ := tr.GetString(strings.ToLower(m.moduleName) + "_unblacklist_give_bl_word")
		_, err := msg.Reply(b, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return err
		}
		return ext.EndGroups
	} else {
		updateCtx := tracing.UpdateContext(ctx)
		allBlWords := blacklists.GetBlacklistSettingsContext(updateCtx, chat.Id).Triggers()
		defer commandAudit(b, ctx, chat, settingsPageBlacklist).done()
		removedBlacklists := applyBlacklistRemove(updateCtx, chat.Id, entries, allBlWords).Removed
		if len(removedBlacklists) <= 0 {
			text, _ := tr.GetString(strings.ToLower(m.moduleName) + "_unblacklist_no_removed_bl")
			_, err := msg.Reply(b, text, nil)
			if err != nil {
				log.Error(err)
				return err
			}
		} else {
			temp, _ := tr.GetString(strings.ToLower(m.moduleName) + "_unblacklist_removed_bl")
			_, err := msg.Reply(b, fmt.Sprintf(temp, strings.Join(removedBlacklists, ", ")), nil)
			if err != nil {
				log.Error(err)
				return err
			}
		}
	}
	return ext.EndGroups
}

func (m moduleStruct) listBlacklists(b *gotgbot.Bot, ctx *ext.Context) error {
	return m.listBlacklistsNamed(b, ctx, "blacklists")
}

// listBlocklists is /blocklists: it honours its own disabled name and, as before, the shared
// name blacklists, so a chat that disabled /blacklists does not show the words through the alias.
func (m moduleStruct) listBlocklists(b *gotgbot.Bot, ctx *ext.Context) error {
	return m.listBlacklistsNamed(b, ctx, "blocklists", "blacklists")
}

// listBlacklistsNamed lists the chat's words unless one of the disabled names covers the command.
func (m moduleStruct) listBlacklistsNamed(b *gotgbot.Bot, ctx *ext.Context, names ...string) error {
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
	msg := ctx.EffectiveMessage
	for _, name := range names {
		if chat_status.CheckDisabledCmd(b, msg, name) {
			return ext.EndGroups
		}
	}
	connectedChat := chat_status.IsUserConnected(b, ctx, false, true)
	if connectedChat == nil {
		return ext.EndGroups
	}
	chat := connectedChat

	var replyMsgId int64

	if reply := msg.ReplyToMessage; reply != nil {
		replyMsgId = reply.MessageId
	} else {
		replyMsgId = msg.MessageId
	}

	rows := slices.Clone(blacklists.GetBlacklistSettingsContext(tracing.UpdateContext(ctx), chat.Id))
	slices.SortFunc(rows, func(a, b *models.BlacklistSettings) int { return strings.Compare(a.Word, b.Word) })

	var messages []string
	if len(rows) > 0 {
		shown := make([]string, 0, len(rows))
		for _, row := range rows {
			shown = append(shown, blacklistShown(*row))
		}
		// A list over Telegram's message limit goes out as several messages, cut between two words.
		header, _ := tr.GetString(strings.ToLower(m.moduleName) + "_ls_bl_list_bl")
		messages = formatting.CodeListMessages(header, shown)
	} else {
		none, _ := tr.GetString(strings.ToLower(m.moduleName) + "_ls_bl_no_blacklisted")
		messages = []string{none}
	}

	for _, text := range messages {
		_, err := msg.Reply(b,
			text,
			&gotgbot.SendMessageOpts{
				ReplyParameters: &gotgbot.ReplyParameters{
					MessageId:                replyMsgId,
					AllowSendingWithoutReply: true,
				},
				ParseMode: formatting.HTML,
			},
		)
		if err != nil {
			log.Error(err)
			return err
		}
	}

	return ext.EndGroups
}

// blacklistActionArgs reads the arguments of /blacklistaction: one word is the lower-cased action
// with seconds 0 (a timed word alone is then the pinned unknown reply); exactly two words whose
// first is a timed action are that action and the second word's duration, or -1 when it is not a
// valid duration (applyBlacklistAction answers bad duration). Any other two or more words are not
// an action (ok false), the pinned choose-an-option reply.
func blacklistActionArgs(args []string) (action string, secs int, ok bool) {
	switch len(args) {
	case 1:
		return strings.ToLower(args[0]), 0, true
	case 2:
		action = strings.ToLower(args[0])
		if !slices.Contains(blacklistTimedActions, action) {
			return "", 0, false
		}
		secs, valid := parsePunishDuration(args[1])
		if !valid {
			secs = -1
		}
		return action, secs, true
	}
	return "", 0, false
}

func (m moduleStruct) setBlacklistAction(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	connectedChat := chat_status.IsUserConnected(b, ctx, true, true)
	if connectedChat == nil {
		return ext.EndGroups
	}
	chat := connectedChat
	user := chat_status.RequireUser(b, ctx)
	if user == nil {
		return ext.EndGroups
	}
	args := ctx.Args()[1:]
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))

	var rMsg string

	if !chat_status.CanUserRestrict(b, ctx, chat, user.Id) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_restrict_cmd_error", "chat_status_restrict_button_error")
		return ext.EndGroups
	}
	if !chat_status.CanBotRestrict(b, ctx, chat) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_bot_restrict_group_error", "chat_status_bot_restrict_error")
		return ext.EndGroups
	}

	if len(args) == 0 {
		words := blacklists.GetBlacklistSettingsContext(tracing.UpdateContext(ctx), chat.Id)
		currAction := words.Action()
		if len(words) > 0 && words[0] != nil {
			currAction = blacklistShownAction(words[0].Action, words[0].ActionSecs)
		}
		temp, _ := tr.GetString(strings.ToLower(m.moduleName) + "_set_bl_action_current_mode")
		rMsg = fmt.Sprintf(temp, html.EscapeString(currAction))
	} else if action, secs, ok := blacklistActionArgs(args); ok {
		defer commandAudit(b, ctx, chat, settingsPageBlacklist).done()
		result := applyBlacklistAction(tracing.UpdateContext(ctx), chat.Id, action, secs)
		switch result.Outcome {
		case blacklistActionUnknown:
			rMsg, _ = tr.GetString(strings.ToLower(m.moduleName) + "_set_bl_action_choose_correct_option")
		case blacklistActionBadDuration:
			rMsg, _ = tr.GetString("blacklists_set_bl_action_bad_duration")
		case blacklistActionSaveFailed:
			rMsg, _ = tr.GetString("blacklists_set_bl_action_update_failed")
		default:
			temp, _ := tr.GetString(strings.ToLower(m.moduleName) + "_set_bl_action_changed_mode")
			rMsg = fmt.Sprintf(temp, html.EscapeString(blacklistShownAction(action, secs)))
		}
	} else {
		rMsg, _ = tr.GetString(strings.ToLower(m.moduleName) + "_set_bl_action_choose_correct_option")
	}
	_, err := msg.Reply(b, rMsg, formatting.Shtml())
	if err != nil {
		log.Error(err)
		return err
	}
	return ext.EndGroups
}

func (m moduleStruct) rmAllBlacklists(b *gotgbot.Bot, ctx *ext.Context) error {
	chat := ctx.EffectiveChat
	user := chat_status.RequireUser(b, ctx)
	if user == nil {
		return ext.EndGroups
	}
	msg := ctx.EffectiveMessage
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))

	if !chat_status.RequireGroup(b, ctx, nil) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_group_only_error", "", chat_status.WithReply())
		return ext.EndGroups
	}
	if !chat_status.RequireUserOwner(b, ctx, chat, user.Id) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_owner_cmd_error", "chat_status_owner_button_error", chat_status.WithReply())
		return ext.EndGroups
	}

	text, _ := tr.GetString(strings.ToLower(m.moduleName) + "_rm_all_bl_ask")
	yesText, _ := tr.GetString("button_yes")
	noText, _ := tr.GetString("button_no")
	_, err := msg.Reply(b, text,
		&gotgbot.SendMessageOpts{
			ReplyMarkup: gotgbot.InlineKeyboardMarkup{
				InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
					{
						{
							Text:         yesText,
							CallbackData: encodeCallbackData("rmAllBlacklist", map[string]string{"a": "yes"}),
						},
						{
							Text:         noText,
							CallbackData: encodeCallbackData("rmAllBlacklist", map[string]string{"a": "no"}),
						},
					},
				},
			},
		},
	)
	if err != nil {
		log.Error(err)
		return err
	}

	return ext.EndGroups
}

func (m moduleStruct) buttonHandler(b *gotgbot.Bot, ctx *ext.Context) error {
	query, ok := callbackQueryFromContext(ctx)
	if !ok {
		return ext.EndGroups
	}
	user := query.From
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
	if query.Message == nil {
		text, _ := tr.GetString("common_callback_message_unavailable")
		_, _ = query.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: text})
		return ext.EndGroups
	}

	if !chat_status.RequireUserOwner(b, ctx, nil, user.Id) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_owner_cmd_error", "chat_status_owner_button_error", chat_status.WithReply())
		return ext.EndGroups
	}

	creatorAction := ""
	if decoded, ok := decodeCallbackData(query.Data, "rmAllBlacklist"); ok {
		creatorAction, _ = decoded.Field("a")
	}
	if creatorAction == "" {
		log.Warnf("[Blacklists] Invalid callback data format: %s", query.Data)
		return answerInvalidCallback(b, ctx, query)
	}
	var helpText string

	switch creatorAction {
	case "yes":
		pressed := query.Message.GetChat()
		chatID := pressed.Id
		defer commandSetting(b, &pressed, pressActorOf(b, &pressed, user), "log_w_blacklist", commandCount(countBlacklist, chatID))()
		if err := blacklists.RemoveAllBlacklist(chatID); err != nil {
			log.WithFields(log.Fields{
				"chatId": chatID,
				"error":  err,
			}).Error("Failed to remove all blacklists")
			helpText, _ = tr.GetString("common_settings_save_failed")
			break
		}
		helpText, _ = tr.GetString(strings.ToLower(m.moduleName) + "_rm_all_bl_button_handler_yes")
	case "no":
		helpText, _ = tr.GetString(strings.ToLower(m.moduleName) + "_rm_all_bl_button_handler_no")
	default:
		return answerInvalidCallback(b, ctx, query)
	}

	_, _, err := query.Message.EditText(b, &gotgbot.EditMessageTextOpts{Text: helpText, ParseMode: formatting.HTML})
	if err != nil {
		log.Error(err)
		return err
	}

	_, err = query.Answer(b,
		&gotgbot.AnswerCallbackQueryOpts{
			Text: helpText,
		},
	)
	if err != nil {
		log.Error(err)
		return err
	}

	return ext.EndGroups
}

func (m moduleStruct) blacklistWatcher(b *gotgbot.Bot, ctx *ext.Context) error {
	chat := ctx.EffectiveChat
	user := ctx.EffectiveSender
	if user == nil {
		return ext.ContinueGroups
	}
	// Linked-channel auto-forwards are the group's own channel posts: deleting one in the discussion
	// group takes its comments with it, and its sender ID is a channel, which no punishment applies to.
	if user.IsAnonymousAdmin() || user.IsLinkedChannel() {
		return ext.ContinueGroups
	}
	if modStaleEdit(ctx) {
		return ext.ContinueGroups
	}

	blSettings := blacklists.GetBlacklistSettingsContext(tracing.UpdateContext(ctx), chat.Id)
	if len(blSettings) == 0 {
		return ext.ContinueGroups
	}

	msg := ctx.EffectiveMessage
	matchText := moderationViewOf(msg).MatchText()
	if ownBotCommand(b, msg) {
		// The name of the bot's own command is nobody's word: a listed "report" leaves /report alone.
		if end := strings.IndexFunc(matchText, unicode.IsSpace); end >= 0 {
			matchText = strings.TrimSpace(matchText[end:])
		} else {
			matchText = ""
		}
	}
	if matchText == "" {
		return ext.ContinueGroups
	}

	matched := blacklistMatch(chat.Id, matchText, blSettings)
	if matched == nil {
		matched = blacklistDisguisedMatch(tracing.UpdateContext(ctx), chat.Id, matchText, blSettings)
	}
	if matched == nil {
		return ext.ContinueGroups
	}

	if !user.IsAnonymousChannel() && user.IsUser() && user.Id() > 0 && chat_status.IsUserAdminForUpdate(b, ctx, chat.Id, user.Id()) {
		return ext.ContinueGroups
	}
	if !user.IsAnonymousChannel() && user.IsUser() && user.Id() > 0 && chat_status.IsApprovedForUpdate(b, ctx, chat.Id, user.Id()) {
		return ext.ContinueGroups
	}

	if !chat_status.IsBotAdmin(b, ctx, chat) {
		return ext.ContinueGroups
	}

	reason := matched.Reason
	if reason == "" {
		reason = "Blacklisted word: '%s'"
	}

	markUpdateModerated(ctx)
	item := modItemOf(msg)
	item.taken = albumTaken(ctx)
	removed := modRemoveModerated(b, item, modDeleteSingle(b, chat.Id, msg.MessageId))
	if modIsEdit(ctx) && removed.gone {
		// The log watcher recorded the earlier text and skips this edit.
		chatForgetModerated(chat.Id, msg.MessageId)
	}
	// The group's notice names the bare word; the record names the entry as the list shows it.
	filled, recorded := blacklistFillReason(reason, matched.Word), blacklistFillReason(reason, blacklistShown(*matched))
	record := modEntry{
		Chat: chat, TargetID: user.Id(), TargetIsChat: !user.IsUser(), TargetName: user.Name(),
		ActorKind: modrecords.ActorRule, Source: modrecords.SourceBlacklist, Reason: recorded, MessageID: msg.MessageId,
	}
	// acted says a punishment took effect or a warn was stored. Without it a confirmed delete is all the
	// rule did, and is what gets recorded.
	acted := false
	defer func() { recordRuleDelete(b, record, removed.confirmed && removed.first && !acted) }()
	if matched.Action == "warn" {
		if user.IsAnonymousChannel() {
			return ext.ContinueGroups
		}
		won, release := modClaimPunish(chat.Id, raidAIItemKey(msg), modIsEdit(ctx))
		if !won {
			return ext.ContinueGroups
		}

		takeRuleActed(ctx)
		clearReason := markRecordReason(ctx, recorded)
		err := warnsModule.warnThisUser(b, ctx, user.Id(), filled, "warn", warnSourceAuto)
		clearReason()
		acted = takeRuleActed(ctx)
		if !acted {
			// No warn was stored.
			release()
		}
		if err != nil {
			if !errors.Is(err, ext.EndGroups) && !errors.Is(err, ext.ContinueGroups) {
				log.Error(err)
			}
			return err
		}
		return ext.ContinueGroups
	}
	p := autoPunishment{Action: matched.Action, Secs: matched.ActionSecs}
	if !autoActionEffective(p.Action, p.Secs) {
		// none, a timed action stored with no duration and a stored action the watcher applies
		// nothing for post nothing (D-08).
		return ext.ContinueGroups
	}
	if !chat_status.CanBotRestrict(b, ctx, chat) {
		return ext.ContinueGroups
	}
	// A claim another list or an earlier view of this message holds punishes nobody again and
	// counts no offence; the delete above is recorded.
	won, release := modClaimPunish(chat.Id, raidAIItemKey(msg), modIsEdit(ctx))
	if !won {
		return ext.ContinueGroups
	}
	p = escalate(tracing.UpdateContext(ctx), b, chat.Id, user.Id(), "blacklist", p)
	applied, notice, err := blacklistPunish(b, ctx, user, p)
	if err != nil {
		if modRefused(err) {
			release()
		}
		log.Error(err)
		return err
	}
	if !notice {
		// Nothing was sent: a sender chat with no form of the action, or an end date refused.
		release()
		return ext.ContinueGroups
	}
	acted = true
	err = blacklistNotice(b, ctx, user, applied, filled)
	record.Action, record.Until = modActionOf(applied), applied.Until
	recordModeration(b, record)
	if err != nil {
		log.Error(err)
		return err
	}
	return ext.ContinueGroups
}

// blacklistPunish applies p, an effective action of the matched word, to the sender, the one place
// the blacklist's punishment is decided (escalate has already resolved p through the escalation ladder). It returns the
// punishment as applied (Until set for a timed one) and whether a notice is due; an error is a
// punishment Telegram refused, which the watcher logs, after which nothing is posted.
//   - mute, kick and ban send today's requests: a mute or a kick of an anonymous channel sends nothing
//     and posts nothing, a ban of one bans the channel (banChatSenderChat);
//   - an effective timed mute or ban (a duration of 1m to 366d) goes through applyTimedPunishment, and
//     a sender chat gets nothing and no notice (D-13: a sender chat has no timed form, and
//     banChatSenderChat would ban it for good). An end date refused locally (errPunishTimeRanOut,
//     logged by the helper) punishes nobody and posts nothing, the blacklist's inert path (the message
//     is already deleted).
func blacklistPunish(b *gotgbot.Bot, ctx *ext.Context, user *gotgbot.Sender, p autoPunishment) (applied autoPunishment, notice bool, err error) {
	chat := ctx.EffectiveChat
	if p.Timed() {
		if !user.IsUser() {
			return p, false, nil
		}
		p.Until, err = applyTimedPunishment(b, chat.Id, user.Id(), p.Action, p.Secs)
		if errors.Is(err, errPunishTimeRanOut) {
			return autoPunishment{Action: p.Action}, false, nil
		}
		return p, err == nil, err
	}
	switch p.Action {
	case "mute":
		if user.IsAnonymousChannel() {
			return p, false, nil
		}
		_, err = b.RestrictChatMember(chat.Id, user.Id(), MutedPermissions, nil)
	case "ban":
		if user.IsAnonymousChannel() {
			_, err = b.BanChatSenderChat(chat.Id, user.Id(), nil)
		} else {
			_, err = b.BanChatMember(chat.Id, user.Id(), nil)
		}
	case "kick":
		if user.IsAnonymousChannel() {
			return p, false, nil
		}
		err = kickMember(b, chat.Id, user.Id())
	}
	return p, err == nil, err
}

// blacklistNotice posts the blacklist's punishment notice after the mute, kick or ban, or the timed mute
// or ban p applied (D-03), through the event message engine: a group's stored blacklist message replaces
// the default, with {action} the word of the action applied and {reason} the reason the default shows (the
// stored reason filled with the matched word), escaped by the engine while the untimed default splices it
// as today (D-14); a timed punishment also fills {duration} and {until} and its default names the duration
// with the reason escaped (D-15, D-16). The site and the reply are the forward blocklist's too
// (listNoticeSite, listNoticeReply); the untimed default is today's request byte for byte, queued as an
// automatic punishment message.
func blacklistNotice(b *gotgbot.Bot, ctx *ext.Context, user *gotgbot.Sender, p autoPunishment, reason string) error {
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
	reply := listNoticeReply(tr, eventmsg.EventBlacklist, eventSenderTarget(user), p, reason)
	return postEvent(listNoticeSite(b, ctx.EffectiveChat, tr), reply)
}

func LoadBlacklists(dispatcher *ext.Dispatcher) {
	SetModuleEnabled(blacklistsModule.moduleName, true)

	dispatcher.AddHandler(helpers.NewBotCommand("blacklists", blacklistsModule.listBlacklists))
	helpers.AddCmdToDisableable("blacklists")
	dispatcher.AddHandler(helpers.NewBotCommand("blocklists", blacklistsModule.listBlocklists))
	helpers.AddCmdToDisableable("blocklists")
	dispatcher.AddHandler(helpers.NewBotCommand("addblacklist", blacklistsModule.addBlacklist))
	dispatcher.AddHandler(helpers.NewBotCommand("blacklist", blacklistsModule.addBlacklist))
	dispatcher.AddHandler(helpers.NewBotCommand("addblocklist", blacklistsModule.addBlacklist))
	dispatcher.AddHandler(helpers.NewBotCommand("blocklist", blacklistsModule.addBlacklist))
	dispatcher.AddHandler(helpers.NewBotCommand("rmblacklist", blacklistsModule.removeBlacklist))
	dispatcher.AddHandler(helpers.NewBotCommand("rmblocklist", blacklistsModule.removeBlacklist))
	dispatcher.AddHandler(helpers.NewBotCommand("unblacklist", blacklistsModule.removeBlacklist))
	dispatcher.AddHandler(helpers.NewBotCommand("blaction", blacklistsModule.setBlacklistAction))
	dispatcher.AddHandler(helpers.NewBotCommand("blacklistaction", blacklistsModule.setBlacklistAction))
	helpers.MultiCommand(dispatcher, []string{"remallbl", "rmallbl", "rmblocklistall", "rmallblocklist"}, blacklistsModule.rmAllBlacklists)
	dispatcher.AddHandler(handlers.NewCallback(callbackquery.Prefix("rmAllBlacklist"), blacklistsModule.buttonHandler))
	// The watcher sees every form of message: what one says is moderationViewOf's to know.
	dispatcher.AddHandlerToGroup(handlers.NewMessage(message.All, unlessCommandJudged(blacklistsModule.blacklistWatcher)).SetAllowEdited(true),
		blacklistsModule.handlerGroup)
	// What newcomers cannot post is asked right after the word list, in the same group.
	dispatcher.AddHandlerToGroup(handlers.NewMessage(message.All, unlessCommandJudged(blacklistsModule.newcomerWatcher)).SetAllowEdited(true),
		blacklistsModule.handlerGroup)
	// The same message posted again and again is asked last; edits are never copies.
	dispatcher.AddHandlerToGroup(handlers.NewMessage(message.All, unlessCommandJudged(blacklistsModule.repeatWatcher)), blacklistsModule.handlerGroup)
}

func init() {
	RegisterLegacyModule("Blacklists", 240, LoadBlacklists)
}
