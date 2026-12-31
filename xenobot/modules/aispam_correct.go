package modules

import (
	"cmp"
	"context"
	"errors"
	"html"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modevidence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/spammarks"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/extraction"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// Corrections of the AI spam filter (Phase 53): the buttons under the log post of a deletion (and
// on /history) and /spam. A button carries only the record's ID; the group, the member and the text
// are read from the stored record and its evidence.

const (
	spamCallbackNamespace = "spam"
	spamHandlerTimeout    = 10 * time.Second
	// modEvidenceLife is how long the text of an AI deletion is kept beside its record.
	modEvidenceLife = modevidence.Life
	// spamBlockUnits is the longest escaped block that always fits under a log post's own lines,
	// whose title and names are cut to 64 runes (TestLogPostShowsAWholeText).
	spamBlockUnits = 2400
)

// What a button does. On a message the filter was not sure about, spamRight reads Spam and deletes it, and
// spamNotSpam reads Fine.
const (
	spamNotSpam = "good"
	spamBan     = "ban"
	spamRight   = "right"
	spamRepost  = "repost"
	spamTrust   = "trust"
	spamView    = "view"
	spamLook    = "look"
)

var spamActions = []string{spamNotSpam, spamBan, spamRight, spamRepost, spamTrust, spamView, spamLook}

// The reads and the writes of a group's marks. Variables only so a test can fail or count them.
var (
	spamMarkGet   = spammarks.Get
	spamMarkSet   = spammarks.Set
	spamMarkClear = spammarks.ClearBad
	spamBadPrints = spammarks.BadFingerprints
)

// aispamMark is the group's mark on a text the filter is about to ask the provider about, "" for
// none. A mark that cannot be read is none: the provider is asked.
func aispamMark(ctx context.Context, chatID int64, fingerprint string) string {
	if fingerprint == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, modRecordTimeout)
	defer cancel()
	verdict, err := spamMarkGet(ctx, chatID, fingerprint)
	if err != nil {
		log.Warnf("[AISpam] the mark of chat %d could not be read: %s", chatID, escalationErrClass(err))
		return ""
	}
	return verdict
}

// markedTextTask is the check of a message where the AI filter is not on: in a group without it, with
// no provider, and for a channel posting as itself. Only a text the group marked as spam has one, and
// it goes the same way as a deletion of the filter. ok is false for everyone the filter spares and
// for whatever cannot be read; a group in practice gets only the report.
//
// It costs a message one read of the group's cached marks. The worker reads the mark again before it
// acts.
func markedTextTask(b *gotgbot.Bot, ctx *ext.Context, text string, view moderationView) (task aispamTask, ok bool) {
	chat, sender := ctx.EffectiveChat, ctx.EffectiveSender
	if chat == nil || sender == nil || chat.Type != "group" && chat.Type != "supergroup" {
		return task, false
	}
	channel := sender.IsAnonymousChannel()
	if _, counts := raidFloodSenderCounts(b, ctx); !channel && (!counts || sender.IsBot()) {
		return task, false
	}
	fingerprint := spamFingerprint(view)
	if fingerprint == "" || !spamIsMarked(chat.Id, fingerprint) || aispamIsOwnCommand(b.Username, ctx.EffectiveMessage) ||
		markExempt(b, chat.Id, sender.Id(), channel) || newcomerWillRemove(b, ctx) {
		return task, false
	}
	practice, act := markedTextMode(chat.Id)
	if !act {
		return task, false
	}
	// A channel's message may name no user.
	task = aispamTaskOf(b, ctx, eventSenderTarget(sender), text, view, fingerprint)
	task.markOnly, task.noCall, task.isChat, task.practice = true, true, channel, practice
	return task, true
}

// spamIsMarked reports whether the group's cached marks hold the text as spam; a read that fails is no.
func spamIsMarked(chatID int64, fingerprint string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), modRecordTimeout)
	defer cancel()
	marked, err := spamBadPrints(ctx, chatID)
	if err != nil {
		log.Warnf("[AISpam] the marks of chat %d could not be read: %s", chatID, escalationErrClass(err))
		return false
	}
	return slices.Contains(marked, fingerprint)
}

// markExempt reports a sender whose marked text stays: approved, an administrator, or either of the
// two that could not be read. A channel is never an administrator.
func markExempt(b *gotgbot.Bot, chatID, senderID int64, channel bool) bool {
	if !channel {
		return memberDeletionExempt(b, chatID, senderID)
	}
	ctx, cancel := context.WithTimeout(context.Background(), deletionRecordTimeout)
	defer cancel()
	approved, err := memberDeletionApprovedLookup(ctx, chatID, senderID)
	return err != nil || approved
}

// markedTextMode reports whether a marked text is acted on in the group, and whether only as a
// practice. Settings that cannot be read, and a practice with nowhere to post, do nothing.
func markedTextMode(chatID int64) (practice, act bool) {
	ctx, cancel := context.WithTimeout(context.Background(), raidSettingsTimeout)
	defer cancel()
	settings, err := aispamSettingsRead(ctx, chatID)
	if err != nil {
		log.Warnf("[AISpam] settings of chat %d could not be read: %s", chatID, escalationErrClass(err))
		return false, false
	}
	practice = settings.Mode() == aispam.ModePractice
	return practice, !practice || aispamPracticeLog(ctx, chatID)
}

// spamBlock is what an admin is shown of a deleted message: the text, then the link targets it
// does not show.
func spamBlock(text, links string) string {
	if links == "" {
		return text
	}
	return text + "\n\n→ " + strings.ReplaceAll(links, "\n", "\n→ ")
}

// spamShownWhole reports whether a block fits the log post and the /history view uncut, whatever
// stands above it.
func spamShownWhole(block string) bool {
	return utf16Units(html.EscapeString(memberReqStripBidi(block))) <= spamBlockUnits
}

// shownText is the judged text as an admin is shown it: a picture's labelled "[photo]", a clip's words
// labelled "[transcript]" after its caption.
func (t aispamTask) shownText() string {
	switch {
	case t.pictureID != "":
		return joinNonEmpty("[photo]", t.text)
	case t.spokenUniqueID != "":
		return joinNonEmpty(t.caption, aispamTranscriptMark+" "+strings.TrimSpace(strings.TrimPrefix(t.text, t.caption)))
	}
	return t.text
}

// aispamEvidence is what is kept of a deleted message: the text (for a picture "[photo]" and the
// caption), what it quoted from another chat, marked with ">", and the judged lines with a word none
// of that shows. A message that cannot be shown whole keeps no fingerprint, so nobody can clear what
// they did not see, and neither does a picture verdict, which judged the picture and not those words.
// One deleted for the group's own mark keeps it all the same: Not spam then only takes that mark away.
func aispamEvidence(task aispamTask) *modevidence.Evidence {
	text := task.shownText()
	if task.quotedExternal != "" {
		text = joinNonEmpty(text, "> "+strings.ReplaceAll(task.quotedExternal, "\n", "\n> "))
	}
	seen := map[string]bool{}
	for _, word := range strings.Fields(text) {
		seen[word] = true
	}
	// Line by line, so a button's label or a contact's name stays readable.
	var hidden []string
	for line := range strings.SplitSeq(task.view.MatchText(), "\n") {
		words := strings.Fields(line)
		if !slices.ContainsFunc(words, func(word string) bool { return !seen[word] }) {
			continue
		}
		for _, word := range words {
			seen[word] = true
		}
		hidden = append(hidden, strings.Join(words, " "))
	}
	links := strings.Join(hidden, "\n")

	evidence := &modevidence.Evidence{
		// A clip's ID too: what was said is never posted again as the member's text, nor kept to improve
		// the filter.
		Text: text, Links: links, MediaID: cmp.Or(task.pictureID, task.spokenUniqueID), ThreadID: task.threadID,
		Language: aispamTruncate(task.messageLanguage, 16), Fingerprint: task.fingerprint,
	}
	if task.pictureID != "" {
		evidence.Fingerprint = ""
	}
	textCut, linksCut := spamCut(text, modevidence.MaxTextRunes), spamCut(links, modevidence.MaxLinksRunes)
	if textCut != text {
		evidence.Repost = modevidence.RepostCut
	}
	if textCut != text || linksCut != links || !spamShownWhole(spamBlock(text, links)) {
		evidence.Text, evidence.Links = textCut, linksCut
		if !task.marked {
			evidence.Fingerprint = ""
		}
	}
	return evidence
}

// spamKeptWhole reports whether an admin is shown all of a kept text.
func spamKeptWhole(e *modevidence.Evidence) bool {
	return e.Repost != modevidence.RepostCut && utf8.RuneCountInString(e.Links) < modevidence.MaxLinksRunes &&
		spamShownWhole(spamBlock(e.Text, e.Links))
}

// spamCut cuts s to at most n characters, the last of them showing that it was cut.
func spamCut(s string, n int) string {
	if runes := []rune(s); len(runes) > n {
		return string(runes[:n-1]) + "…"
	}
	return s
}

func spamData(what string, recordID int64) string {
	return encodeCallbackData(spamCallbackNamespace, map[string]string{"a": what, "r": strconv.FormatInt(recordID, 10)})
}

// spamDecode reads a button's data: exactly a (an action) and r (a record ID in its canonical
// form). The data is not authenticated, so this authorizes nothing.
func spamDecode(data string) (what string, recordID int64, ok bool) {
	decoded, ok := decodeCallbackData(data, spamCallbackNamespace)
	if !ok || len(decoded.Fields) != 2 || !slices.Contains(spamActions, decoded.Fields["a"]) {
		return "", 0, false
	}
	recordID, err := strconv.ParseInt(decoded.Fields["r"], 10, 64)
	if err != nil || recordID <= 0 || strconv.FormatInt(recordID, 10) != decoded.Fields["r"] {
		return "", 0, false
	}
	return decoded.Fields["a"], recordID, true
}

func spamButton(tr *i18n.Translator, key, what string, recordID int64) gotgbot.InlineKeyboardButton {
	return gotgbot.InlineKeyboardButton{Text: settingsText(tr, key), CallbackData: spamData(what, recordID)}
}

// spamPostButtons are the buttons under the log post of a record with a text.
func spamPostButtons(tr *i18n.Translator, rec modrecords.Record) *gotgbot.InlineKeyboardMarkup {
	return &gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{spamButtons(tr, rec)}}
}

// spamButtons are Not spam and Ban for a deletion, Right and Not spam for a practice hit and Spam and Fine
// for a message the filter was not sure about. A channel gets no Ban, which spamProtected refuses.
func spamButtons(tr *i18n.Translator, rec modrecords.Record) []gotgbot.InlineKeyboardButton {
	button := func(key, what string) gotgbot.InlineKeyboardButton { return spamButton(tr, key, what, rec.ID) }
	switch {
	case rec.Source == modrecords.SourceAIDoubt:
		return []gotgbot.InlineKeyboardButton{button("spam_btn_spam", spamRight), button("spam_btn_fine", spamNotSpam)}
	case rec.Practice:
		return []gotgbot.InlineKeyboardButton{button("spam_btn_right", spamRight), button("spam_btn_not_spam", spamNotSpam)}
	case rec.TargetIsChat:
		return []gotgbot.InlineKeyboardButton{button("spam_btn_not_spam", spamNotSpam)}
	}
	return []gotgbot.InlineKeyboardButton{button("spam_btn_not_spam", spamNotSpam), button("spam_btn_ban", spamBan)}
}

// spamBanOnly is the button under the log post of a record that has no text to judge.
func spamBanOnly(tr *i18n.Translator, recordID int64) *gotgbot.InlineKeyboardMarkup {
	return &gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{{
		spamButton(tr, "spam_btn_ban", spamBan, recordID),
	}}}
}

// spamCorrectable reports whether a record is a deletion of the filter nobody decided on yet.
func spamCorrectable(r modrecords.Record) bool {
	return spamJudged(r) && r.CorrectedAt == nil
}

// spamJudged reports whether a record is a verdict of the AI spam filter, sure or not, or of an admin's mark, the
// kinds that have a text and that the buttons act on. A deletion by /spam itself is not one.
func spamJudged(r modrecords.Record) bool {
	return r.Action == modrecords.ActionDelete &&
		(r.Source == modrecords.SourceAISpam && r.ActorKind == modrecords.ActorAI || r.Source == modrecords.SourceSpamMark ||
			r.Source == modrecords.SourceAIDoubt)
}

// spamDeletedByAI reports a deletion the filter itself decided on.
func spamDeletedByAI(r *modrecords.Record) bool {
	return r.Source == modrecords.SourceAISpam && r.ActorKind == modrecords.ActorAI && !r.Practice
}

// correctionPress is one press of a spam| button.
type correctionPress struct {
	ctx      context.Context
	query    *gotgbot.CallbackQuery
	tr       *i18n.Translator // the presser's language
	recordID int64
	quiet    bool // the press is answered by what it shows, with no alert
}

func (moduleStruct) spamCallback(b *gotgbot.Bot, ctx *ext.Context) error {
	defer error_handling.RecoverFromPanic("spamCallback", "AISpam")
	query := ctx.CallbackQuery
	if query == nil {
		return ext.EndGroups
	}
	what, recordID, ok := spamDecode(query.Data)
	callCtx, cancel := context.WithTimeout(context.Background(), spamHandlerTimeout)
	defer cancel()
	press := correctionPress{ctx: callCtx, query: query, recordID: recordID}
	press.tr = i18n.MustNewTranslator(lang.GetUserLanguage(callCtx, query.From.Id))
	if !ok {
		what = "" // answered like every other refusal
	}
	spamCorrect(b, press, what)
	return ext.EndGroups
}

// spamCorrect does what a button asks and answers the press exactly once. what is "good" (not
// spam), "ban", "right" (the verdict was right), "repost", "trust" (what /approve does), "view" (the evidence,
// from /history) or "look" (the same from the AI spam page's list).
func spamCorrect(b *gotgbot.Bot, press correctionPress, what string) {
	text := settingsText(press.tr, "spam_unavailable")
	defer func() {
		opts := &gotgbot.AnswerCallbackQueryOpts{Text: text, ShowAlert: true}
		if press.quiet {
			opts = &gotgbot.AnswerCallbackQueryOpts{}
		}
		if _, err := b.AnswerCallbackQueryWithContext(press.ctx, press.query.Id, opts); err != nil {
			log.WithField("user_id", press.query.From.Id).Debugf("[AISpam] a button was not answered: %s", escalationErrClass(err))
		}
	}()
	if answer := spamApply(b, &press, what); answer != "" {
		text = answer
	}
}

// spamTakes reports whether the buttons act on the record: any of them on a verdict of the AI filter,
// Ban alone on the reaction rule's record.
func spamTakes(rec modrecords.Record, what string) bool {
	return spamJudged(rec) || what == spamBan && reactionRecord(rec)
}

// spamApply checks a press in order (the record, the place, the presser's live rights, then the
// one conditional update) and acts on it. It returns what to tell the presser, "" for a refusal.
func spamApply(b *gotgbot.Bot, press *correctionPress, what string) string {
	query := press.query
	if what == "" || query.Message == nil || query.From.Id <= 0 {
		return ""
	}
	rec, err := modrecords.Get(press.ctx, press.recordID)
	if err != nil || rec == nil || !spamTakes(*rec, what) || !spamPlace(press.ctx, query, rec.ChatID) {
		return ""
	}
	presser, err := lockdownLivePresserContext(press.ctx, b, rec.ChatID, query.From.Id)
	if err != nil || staffIssuerSkipReason(presser) != "" {
		return ""
	}
	private := query.Message.GetChat().Type == "private"
	switch what {
	case spamRepost:
		return spamDoRepost(b, press, rec, presser.IsAnonymous)
	case spamTrust:
		return spamDoTrust(b, press, rec, presser.IsAnonymous)
	case spamView, spamLook:
		if !private {
			return ""
		}
		if what == spamLook {
			spamShowLook(b, press, rec)
			return ""
		}
		if rec.CorrectedAt != nil {
			return spamDecided(b, press, rec)
		}
		spamShowEvidence(b, press, rec)
		return ""
	case spamRight:
		// The post of a deletion has no Right, only the page's list has.
		if !rec.Practice && (!private || !spamDeletedByAI(rec)) {
			return ""
		}
		if rec.Source == modrecords.SourceAIDoubt {
			if refusal := spamDoubtRefusal(b, press, rec); refusal != "" {
				return refusal
			}
		}
	case spamBan:
		if rec.Practice || spamProtected(b, rec) {
			return ""
		}
	}

	return spamDecide(b, press, rec, what, presser.IsAnonymous)
}

// spamDecide takes the record for the presser with the one conditional update, does what was asked
// and gives the record back when that did not happen for certain.
func spamDecide(b *gotgbot.Bot, press *correctionPress, rec *modrecords.Record, what string, anonymous bool) string {
	query := press.query
	// The time is kept at the database's precision, so the give-back below names this very update.
	at := time.Now().UTC().Truncate(time.Microsecond)
	won, current, err := modrecords.Correct(press.ctx, rec.ID, query.From.Id, at)
	if err != nil || current == nil {
		return ""
	}
	if !won {
		return spamDecided(b, press, current)
	}
	var answer string
	var failed bool // the effect did not happen for certain
	if what == spamBan {
		answer, failed = spamDoBan(b, press, rec, anonymous)
	} else {
		answer, failed = spamDoMark(b, press, rec, what)
		// A doubt's Spam that deletes is posted as that deletion alone.
		recorded := false
		if !failed && what == spamRight && rec.Source == modrecords.SourceAIDoubt {
			var told string
			told, recorded = spamDeleteDoubt(b, press, rec, anonymous)
			answer += " " + told
		}
		if !failed && !recorded {
			logSpamDecision(b, *rec, query.From, anonymous, spamDecisionButton(rec, what))
		}
	}
	if !failed {
		spamDecisionKept(press.ctx, rec, what)
	}
	if failed {
		ctx, cancel := context.WithTimeout(context.Background(), modRecordTimeout)
		defer cancel()
		if err := modrecords.Uncorrect(ctx, rec.ID, query.From.Id, at); err != nil {
			log.Warnf("[AISpam] the correction of record %d was not given back: %s", rec.ID, escalationErrClass(err))
		}
	}
	return answer
}

// spamDecisionKept notes a decision that stands: "Not spam" says the filter was wrong, and a group
// that helps improve the filter keeps the text under the decision's label.
func spamDecisionKept(ctx context.Context, rec *modrecords.Record, what string) {
	label := modevidence.LabelBad
	if what == spamNotSpam {
		label = modevidence.LabelGood
		ctx, cancel := context.WithTimeout(ctx, modRecordTimeout)
		defer cancel()
		if err := modrecords.Overturn(ctx, rec.ID); err != nil {
			log.Warnf("[AISpam] record %d of chat %d was not counted as wrong: %s", rec.ID, rec.ChatID, escalationErrClass(err))
		}
	}
	spamKeepLabelled(ctx, rec.ChatID, rec.ID, label)
}

// spamDecided names the admin who decided first, unless they act anonymously now or cannot be
// read; "" for a record nobody holds.
func spamDecided(b *gotgbot.Bot, press *correctionPress, rec *modrecords.Record) string {
	if rec.CorrectedBy == 0 {
		return ""
	}
	member, err := lockdownLiveMemberContext(press.ctx, b, rec.ChatID, rec.CorrectedBy)
	if err != nil || member.IsAnonymous {
		return settingsText(press.tr, "spam_decided_anon")
	}
	_, name, _ := extraction.GetUserInfo(rec.CorrectedBy)
	name = cmp.Or(plainName(name), strconv.FormatInt(rec.CorrectedBy, 10))
	return settingsText(press.tr, "spam_decided", i18n.TranslationParams{"name": name})
}

// spamShowEvidence turns the /history message into the view of one deletion: what was deleted, with
// Not spam and Back. It is the only place /history corrects from.
func spamShowEvidence(b *gotgbot.Bot, press *correctionPress, rec *modrecords.Record) {
	evidence, err := modevidence.Get(press.ctx, rec.ID)
	if err != nil {
		log.Warnf("[AISpam] the text of record %d could not be read: %s", rec.ID, escalationErrClass(err))
		return
	}
	// The page Back returns to is the one that holds the record.
	rows, err := modrecords.ListForTarget(press.ctx, rec.ChatID, rec.TargetID, 0, 1000)
	if err != nil {
		log.Warnf("[AISpam] the history of record %d could not be read: %s", rec.ID, escalationErrClass(err))
		return
	}
	offset := max(slices.IndexFunc(rows, func(r modrecords.Record) bool { return r.ID == rec.ID }), 0)
	offset -= offset % historyPageSize

	back := gotgbot.InlineKeyboardButton{
		Text: settingsText(press.tr, "staff_panel_prev"),
		CallbackData: encodeCallbackData(histCallbackNamespace, map[string]string{
			"c": strconv.FormatInt(rec.ChatID, 10), "t": strconv.FormatInt(rec.TargetID, 10), "o": strconv.Itoa(offset),
		}),
	}
	spamShowMessage(b, press, rec, recordActionWord(press.tr, rec.Action), "spam_view_expired", evidence,
		[]gotgbot.InlineKeyboardButton{spamButton(press.tr, "spam_btn_not_spam", spamNotSpam, rec.ID)}, back)
}

// spamShowMessage turns the pressed private message into the view of one record: the group, the member, the date
// with line, the kept text (or the words of expiredKey), the row of buttons and back.
func spamShowMessage(b *gotgbot.Bot, press *correctionPress, rec *modrecords.Record, line, expiredKey string,
	evidence *modevidence.Evidence, row []gotgbot.InlineKeyboardButton, back gotgbot.InlineKeyboardButton,
) {
	_, name, _ := extraction.GetUserInfo(rec.TargetID)
	user := "<code>" + strconv.FormatInt(rec.TargetID, 10) + "</code>"
	if name = plainName(name); name != "" && rec.TargetIsChat {
		user = html.EscapeString(name) + " (" + user + ")"
	} else if name != "" {
		user = formatting.MentionHtml(rec.TargetID, name) + " (" + user + ")"
	}
	text := settingsText(press.tr, "history_title", i18n.TranslationParams{"group": html.EscapeString(plainName(memoriesTitle(press.ctx, rec.ChatID)))}) +
		"\n" + settingsText(press.tr, "history_user", i18n.TranslationParams{"user": user}) +
		"\n" + recordDate(rec.CreatedAt, chatClock(press.ctx, rec.ChatID)) + " · " + line
	if evidence == nil {
		text += "\n\n" + settingsText(press.tr, expiredKey)
	} else {
		text = modLogWithEvidence(text, spamBlock(evidence.Text, evidence.Links))
	}
	rows := [][]gotgbot.InlineKeyboardButton{}
	if len(row) > 0 {
		rows = append(rows, row)
	}
	_, _, err := b.EditMessageTextWithContext(press.ctx, &gotgbot.EditMessageTextOpts{
		ChatId: press.query.From.Id, MessageId: press.query.Message.GetMessageId(), Text: text, ParseMode: formatting.HTML,
		LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
		ReplyMarkup:        gotgbot.InlineKeyboardMarkup{InlineKeyboard: append(rows, []gotgbot.InlineKeyboardButton{back})},
	})
	if err != nil && !isMessageNotModified(err) {
		log.Debugf("[AISpam] the view of record %d was not shown: %s", rec.ID, escalationErrClass(err))
		return
	}
	press.quiet = true
}

// spamPlace reports whether a press comes from where the buttons of the group's records are: its
// current log channel, or the presser's own private chat (/history).
func spamPlace(ctx context.Context, query *gotgbot.CallbackQuery, chatID int64) bool {
	chat := query.Message.GetChat()
	if chat.Type == "private" {
		return chat.Id == query.From.Id
	}
	settings, err := logchannels.LoadContext(ctx, chatID)
	return err == nil && settings != nil && settings.LogChannelID == chat.Id
}

// spamProtected reports a target /ban refuses.
func spamProtected(b *gotgbot.Bot, rec *modrecords.Record) bool {
	return rec.TargetIsChat || rec.TargetID <= 0 || rec.TargetID == b.Id || staffServiceUserIDs[rec.TargetID] ||
		chat_status.IsUserAdmin(b, rec.ChatID, rec.TargetID)
}

// spamDoMark remembers the text as good (not spam) or bad (the practice verdict was right). A text
// deleted for real, shown whole and called good can then be reposted. failed says for certain that
// nothing was remembered of a text that could be.
func spamDoMark(b *gotgbot.Bot, press *correctionPress, rec *modrecords.Record, what string) (answer string, failed bool) {
	verdict := spammarks.VerdictGood
	answer, forgotten := settingsText(press.tr, "spam_marked"), settingsText(press.tr, "spam_not_remembered")
	switch {
	case what == spamRight && rec.Source == modrecords.SourceAIDoubt:
		verdict, answer, forgotten = spammarks.VerdictBad, settingsText(press.tr, "spam_confirmed"), settingsText(press.tr, "spam_doubt_not_remembered")
	case what == spamRight:
		verdict, answer, forgotten = spammarks.VerdictBad, settingsText(press.tr, "spam_confirmed"), settingsText(press.tr, "spam_confirmed_not_remembered")
	case rec.Practice:
		// Nothing was deleted, so the answer does not speak of deleting it again.
		forgotten = answer + " " + settingsText(press.tr, "spam_doubt_not_remembered")
	}
	evidence, err := modevidence.Get(press.ctx, rec.ID)
	if err != nil {
		log.Warnf("[AISpam] the text of record %d in chat %d could not be read: %s", rec.ID, rec.ChatID, escalationErrClass(err))
		return settingsText(press.tr, "spam_mark_failed"), true
	}
	switch {
	case evidence == nil || evidence.Fingerprint == "":
		answer = forgotten
	case rec.Source == modrecords.SourceSpamMark && what == spamNotSpam && !spamKeptWhole(evidence):
		// Deleted for the group's mark and not shown whole: the mark goes, but nothing calls the text good.
		if err := spamMarkClear(press.ctx, rec.ChatID, evidence.Fingerprint); err != nil {
			log.Warnf("[AISpam] the mark of record %d in chat %d was not removed: %s", rec.ID, rec.ChatID, escalationErrClass(err))
			return settingsText(press.tr, "spam_mark_failed"), true
		}
		answer = forgotten
	default:
		if err := spamMarkSet(press.ctx, rec.ChatID, evidence.Fingerprint, verdict, press.query.From.Id); err != nil {
			log.Warnf("[AISpam] the text of record %d in chat %d was not marked: %s", rec.ID, rec.ChatID, escalationErrClass(err))
			if errors.Is(err, spammarks.ErrNotStored) {
				return settingsText(press.tr, "spam_mark_failed"), true
			}
			return settingsText(press.tr, "spam_unknown"), false
		}
	}
	repost := false
	// A contact, or a button under a picture, has no text of its own to post again.
	if what == spamNotSpam && !rec.Practice && evidence != nil && evidence.MediaID == "" && evidence.Text != "" &&
		spamShownWhole(evidence.Text) {
		if repost, err = modevidence.OfferRepost(press.ctx, rec.ID); err != nil {
			log.Warnf("[AISpam] record %d of chat %d cannot be reposted: %s", rec.ID, rec.ChatID, escalationErrClass(err))
		}
	}
	var next []string
	if repost {
		next = append(next, spamRepost)
	}
	if what == spamNotSpam && spamTrustable(rec) {
		next = append(next, spamTrust)
	}
	spamEditButtons(b, press, rec, "", next...)
	return answer, false
}

// spamTrustable reports a member whose message the filter took by mistake: a person, and a message that was, or in
// practice would have been, deleted.
func spamTrustable(rec *modrecords.Record) bool {
	return !rec.TargetIsChat && rec.TargetID > 0 && rec.Source != modrecords.SourceAIDoubt
}

// spamDoTrust approves the member of a record an admin called not spam, as /approve does.
func spamDoTrust(b *gotgbot.Bot, press *correctionPress, rec *modrecords.Record, anonymous bool) string {
	if !rec.Overturned || !spamTrustable(rec) {
		return ""
	}
	approver := press.query.From.Id
	if anonymous {
		approver = lockdownGroupAnonymousBot // as /approve of an anonymous admin
	}
	chat := modRecordChat(rec.ChatID)
	// anonymous comes from the live record the press was judged by.
	by := logKnown(logActorFrom(press.query.From))
	if anonymous {
		by = logKnown(logActor{Anonymous: true})
	}
	already, err := approveMember(b, chat, rec.TargetID, approver, "", by)
	if err != nil {
		log.Warnf("[AISpam] user %d was not approved in chat %d: %s", rec.TargetID, rec.ChatID, escalationErrClass(err))
		return settingsText(press.tr, "spam_try_again")
	}
	spamEditButtons(b, press, rec, spamRepost)
	if already {
		return settingsText(press.tr, "spam_already_trusted")
	}
	return settingsText(press.tr, "spam_trusted")
}

// spamDoBan is the permanent ban of /ban, recorded as the presser's. failed says Telegram refused
// it.
func spamDoBan(b *gotgbot.Bot, press *correctionPress, rec *modrecords.Record, anonymous bool) (answer string, failed bool) {
	if _, err := b.BanChatMemberWithContext(press.ctx, rec.ChatID, rec.TargetID, nil); err != nil {
		log.Warnf("[AISpam] the ban of user %d in chat %d failed: %s", rec.TargetID, rec.ChatID, escalationErrClass(err))
		// Anything but a 4xx refusal may follow a ban that took effect.
		if isTelegramClientError(err) {
			return settingsText(press.tr, "spam_ban_failed"), true
		}
		return settingsText(press.tr, "spam_unknown"), false
	}
	tr := press.tr
	if press.query.Message.GetChat().Type != "private" {
		tr = modLogTranslator(press.ctx, rec.ChatID)
	}
	spamReplaceButtons(b, press, rec, "", nil, wipeRow(tr, rec.ChatID, rec.TargetID, true))
	recordModeration(b, spamPresserEntry(press, rec, modrecords.ActionBan, anonymous))
	return settingsText(press.tr, "spam_banned"), false
}

// spamDoRepost puts a text called not spam back into its topic, once.
func spamDoRepost(b *gotgbot.Bot, press *correctionPress, rec *modrecords.Record, anonymous bool) string {
	evidence, err := modevidence.Get(press.ctx, rec.ID)
	if err != nil || evidence == nil {
		return ""
	}
	// The claim is one conditional update: it wins only after "Not spam" offered the repost.
	claimed, err := modevidence.ClaimRepost(press.ctx, rec.ID)
	if err != nil {
		return ""
	}
	if !claimed {
		if evidence.Repost == modevidence.RepostDone {
			return settingsText(press.tr, "spam_already_reposted")
		}
		return ""
	}

	// The group reads this, so it is in the group's language; the member's name is read live.
	groupTr := modLogTranslator(press.ctx, rec.ChatID)
	name := ""
	if member, err := lockdownLiveMemberContext(press.ctx, b, rec.ChatID, rec.TargetID); err == nil {
		name = plainName(member.User.FirstName)
	}
	name = cmp.Or(name, settingsText(groupTr, "spam_a_member"))
	text := settingsText(groupTr, "spam_wrote", i18n.TranslationParams{"name": html.EscapeString(name)}) +
		"\n" + html.EscapeString(cmp.Or(evidence.RepostText, evidence.Text))
	_, err = b.SendMessageWithContext(press.ctx, rec.ChatID, text, &gotgbot.SendMessageOpts{
		ParseMode: formatting.HTML, MessageThreadId: evidence.ThreadID,
		LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
	})
	if err != nil {
		log.Warnf("[AISpam] record %d of chat %d was not reposted: %s", rec.ID, rec.ChatID, escalationErrClass(err))
		// Only an error answer of Telegram says nothing was sent, a rate limit included; after a
		// timeout or a 5xx the claim stays.
		var tgErr *gotgbot.TelegramError
		if errors.As(err, &tgErr) && tgErr.Code >= 400 && tgErr.Code < 500 {
			if err := modevidence.ReleaseRepost(press.ctx, rec.ID); err != nil {
				log.Warnf("[AISpam] the repost of record %d was not released: %s", rec.ID, escalationErrClass(err))
			}
		}
		return settingsText(press.tr, "spam_repost_failed")
	}
	logSpamDecision(b, *rec, press.query.From, anonymous, spamDecisionButton(rec, spamRepost))
	spamEditButtons(b, press, rec, spamTrust)
	return settingsText(press.tr, "spam_reposted")
}

// spamNextLabels are the buttons that follow a decision.
var spamNextLabels = map[string]string{spamRepost: "spam_btn_repost", spamTrust: "spam_btn_trust"}

// spamEditButtons takes the record's buttons off the pressed message, all but the one that does keep, and puts
// the buttons of next where the first of them was. Other buttons (the /history pager, other records) stay.
func spamEditButtons(b *gotgbot.Bot, press *correctionPress, rec *modrecords.Record, keep string, next ...string) {
	spamReplaceButtons(b, press, rec, keep, next, nil)
}

// spamReplaceButtons is spamEditButtons with a row of its own below the record's buttons, nil for none.
func spamReplaceButtons(b *gotgbot.Bot, press *correctionPress, rec *modrecords.Record, keep string, next []string,
	added []gotgbot.InlineKeyboardButton,
) {
	var markup *gotgbot.InlineKeyboardMarkup
	switch msg := press.query.Message.(type) {
	case gotgbot.Message:
		markup = msg.ReplyMarkup
	case *gotgbot.Message:
		markup = msg.ReplyMarkup
	}
	if markup == nil {
		return
	}
	chat := press.query.Message.GetChat()
	tr := press.tr
	if len(next) > 0 && chat.Type != "private" {
		tr = modLogTranslator(press.ctx, rec.ChatID)
	}
	rows := [][]gotgbot.InlineKeyboardButton{}
	for _, row := range markup.InlineKeyboard {
		var kept []gotgbot.InlineKeyboardButton
		ours := false
		for _, button := range row {
			what, id, ok := spamDecode(button.CallbackData)
			if !ok || id != rec.ID || what == keep {
				kept = append(kept, button)
				continue
			}
			ours = true
			for _, what := range next {
				kept = append(kept, spamButton(tr, spamNextLabels[what], what, rec.ID))
			}
			next = nil
		}
		if len(kept) > 0 {
			rows = append(rows, kept)
		}
		if ours && len(added) > 0 {
			rows, added = append(rows, added), nil
		}
	}
	_, _, err := b.EditMessageReplyMarkupWithContext(press.ctx, &gotgbot.EditMessageReplyMarkupOpts{
		ChatId: chat.Id, MessageId: press.query.Message.GetMessageId(),
		ReplyMarkup: gotgbot.InlineKeyboardMarkup{InlineKeyboard: rows},
	})
	if err != nil {
		log.Debugf("[AISpam] the buttons of record %d were not edited: %s", rec.ID, escalationErrClass(err))
	}
}

// spamAnon is the re-entry of /spam after an anonymous admin's proof tap.
func spamAnon(b *gotgbot.Bot, ctx *ext.Context) error {
	c, err := helpers.BuildCommandContext(b, ctx)
	if err != nil {
		return ext.EndGroups
	}
	return aispamModule.spam(c)
}

// spamRemembers reports whether /spam on msg marks and keeps its text. Words under a picture or
// other media are spam of their own only when they point somewhere, with a link or an @name.
func spamRemembers(msg *gotgbot.Message) bool {
	if msg.Text != "" || msg.Poll != nil || msg.RichMessage != nil || msg.Checklist != nil || msg.Contact != nil {
		return true
	}
	// Telegram marks a bare domain as a link; the pattern also covers one written with a path.
	return moderationHasLink(msg) || len(aispamLinkDomains(msg, msg.Caption)) > 0 || spamScrubBare.MatchString(msg.Caption) ||
		spamScrubName.MatchString(msg.Caption)
}

// spam answers /spam in reply to a message the filter missed: the message (its whole album) is
// deleted, recorded as the admin's and, when spamRemembers and long enough, marked bad. The group
// hears only a refusal, or that the text was not remembered.
func (moduleStruct) spam(c *helpers.CommandContext) error {
	reply := extraction.ReplyTarget(c.Msg)
	if reply == nil || reply.GetSender() == nil {
		spamReply(c, "spam_usage")
		return ext.EndGroups
	}
	sender := reply.GetSender()
	targetID, isChat, name := sender.Id(), sender.Chat != nil, sender.FirstName()
	switch {
	case targetID == c.Bot.Id:
		spamReply(c, "common_cannot_target_self")
		return ext.EndGroups
	case reply.IsAutomaticForward || targetID == c.Chat.Id:
		// The linked channel and an anonymous admin speak with the admins' authority.
		spamReply(c, "common_cannot_target_admin")
		return ext.EndGroups
	case !isChat && staffServiceUserIDs[targetID]:
		spamReply(c, "spam_cannot_target")
		return ext.EndGroups
	case !isChat:
		member, err := lockdownLiveMember(c.Bot, c.Chat.Id, targetID)
		if err != nil {
			log.Warnf("[AISpam] live check of user %d in chat %d failed: %s", targetID, c.Chat.Id, escalationErrClass(err))
			spamReply(c, "lockdown_check_failed")
			return ext.EndGroups
		}
		if member.Status == gotgbot.ChatMemberStatusCreator || member.Status == gotgbot.ChatMemberStatusAdministrator {
			spamReply(c, "common_cannot_target_admin")
			return ext.EndGroups
		}
	}

	task := aispamTask{
		bot: c.Bot, chatID: c.Chat.Id, messageID: reply.MessageId, userID: targetID, itemKey: raidAIItemKey(reply),
		text: aispamMessageText(reply), view: moderationViewOf(reply),
	}
	removed := aispamRemove(task)
	if !removed.confirmed {
		spamReply(c, "spam_delete_failed")
		return ext.EndGroups
	}
	if fingerprint := spamFingerprint(task.view); fingerprint == "" || !spamRemembers(reply) {
		spamReply(c, "spam_deleted_not_remembered")
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), modRecordTimeout)
		defer cancel()
		if err := spamMarkSet(ctx, c.Chat.Id, fingerprint, spammarks.VerdictBad, c.User.Id); err != nil {
			log.Warnf("[AISpam] a text of chat %d was not marked: %s", c.Chat.Id, escalationErrClass(err))
			spamReply(c, "spam_deleted_mark_failed")
		}
	}
	if removed.first {
		id := recordModeration(c.Bot, byAdmin(c.Ctx, c.User, modEntry{
			Chat: c.Chat, TargetID: targetID, TargetIsChat: isChat, TargetName: name,
			Action: modrecords.ActionDelete, Source: modrecords.SourceAISpam, MessageID: reply.MessageId,
		}))
		if id > 0 && spamRemembers(reply) {
			task.quotedExternal = task.view.QuotedExternal
			if media, ok := raidAIMediaRef(reply); ok {
				task.pictureID = media.FileUniqueID
			}
			spamKeepMissed(c.Chat.Id, id, task)
		}
	}
	return ext.EndGroups
}

func spamReply(c *helpers.CommandContext, key string) {
	if _, err := c.Msg.Reply(c.Bot, settingsText(c.Tr, key), formatting.Shtml()); err != nil {
		log.WithField("chat_id", c.Chat.Id).Debugf("[AISpam] the answer could not be sent: %s", escalationErrClass(err))
	}
}
