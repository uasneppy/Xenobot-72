//go:build testtools

package modules

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	log "github.com/sirupsen/logrus"
	logrustest "github.com/sirupsen/logrus/hooks/test"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aiusage"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modevidence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/reportcards"
	"github.com/uasneppy/Xenobot-72/xenobot/db/spammarks"
)

// upkeepRecord stores one ban of target in chat, created at.
func upkeepRecord(t *testing.T, chat, target int64, at time.Time) int64 {
	t.Helper()
	id, err := modrecords.Add(context.Background(), modrecords.Record{
		ChatID: chat, TargetID: target, ActorKind: modrecords.ActorRule,
		Action: modrecords.ActionBan, Source: modrecords.SourceFlood, CreatedAt: at,
	})
	if err != nil {
		t.Fatalf("modrecords.Add: %v", err)
	}
	t.Cleanup(func() { db.DB.Where("id = ?", id).Delete(&models.ChatModRecord{}) })
	return id
}

// upkeepRecords returns the IDs of the chat's records about target, newest first.
func upkeepRecords(t *testing.T, chat, target int64) []int64 {
	t.Helper()
	rows, err := modrecords.ListForTarget(context.Background(), chat, target, 0, 100)
	if err != nil {
		t.Fatalf("ListForTarget: %v", err)
	}
	ids := make([]int64, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	return ids
}

func upkeepGet(t *testing.T, id int64) *modrecords.Record {
	t.Helper()
	row, err := modrecords.Get(context.Background(), id)
	if err != nil {
		t.Fatalf("modrecords.Get: %v", err)
	}
	return row
}

// skipOnePost records one automatic action more than a minute's cap posts, so one summary waits,
// and moves to the next minute.
func skipOnePost(s *modLogSite, target int64) {
	for range modLogPerMinute + 1 {
		recordModeration(s.bot, s.rule(target, modrecords.ActionKick))
	}
	s.now = s.now.Add(time.Minute)
}

func TestModRecordSweep(t *testing.T) {
	day := 24 * time.Hour
	t.Run("records older than a year go in bounded batches", func(t *testing.T) {
		mreqSwap(t, &modRecordSweepBatch, 2)
		mreqSwap(t, &modRecordSweepBatches, 2)
		chat, target := uniqueModuleChatID(), uniqueLinkOwnerID()
		for i := range 5 {
			upkeepRecord(t, chat, target, time.Now().Add(-366*day-time.Duration(i)*time.Minute))
		}
		young := upkeepRecord(t, chat, target, time.Now().Add(-364*day))

		runStaffSweep(context.Background(), newModuleTestBot(newStaffBotClient().moduleBotClient))
		if got := upkeepRecords(t, chat, target); len(got) != 2 || got[0] != young {
			t.Fatalf("after one cycle of 2 batches of 2 the rows are %v, want the young one and one old", got)
		}
		runStaffSweep(context.Background(), newModuleTestBot(newStaffBotClient().moduleBotClient))
		if got := upkeepRecords(t, chat, target); !slices.Equal(got, []int64{young}) {
			t.Fatalf("rows = %v, want only the record of 364 days ago", got)
		}
	})

	t.Run("AI usage older than 90 days goes", func(t *testing.T) {
		chat := uniqueModuleChatID()
		t.Cleanup(func() {
			if err := db.DB.Where("chat_id = ?", chat).Delete(&models.ChatAIUsage{}).Error; err != nil {
				t.Errorf("remove the usage rows: %v", err)
			}
		})
		for _, age := range []time.Duration{91 * day, 89 * day} {
			row := aiusage.Row{ChatID: chat, Lane: aiusage.LaneBrief, Provider: "google", Calls: int64(age / day)}
			if err := aiusage.Add(context.Background(), time.Now().Add(-age), []aiusage.Row{row}); err != nil {
				t.Fatalf("aiusage.Add: %v", err)
			}
		}
		runStaffSweep(context.Background(), newModuleTestBot(newStaffBotClient().moduleBotClient))
		rows, err := aiusage.Sum(context.Background(), chat, time.Now().Add(-200*day))
		if err != nil || len(rows) != 1 || rows[0].Calls != 89 {
			t.Fatalf("rows = %+v (err %v), want only the day 89 days ago", rows, err)
		}
	})

	t.Run("waiting summaries are posted, unless another replica holds the sweep", func(t *testing.T) {
		mr := withMiniredisServer(t)
		s := newModLogSite(t)
		target := uniqueLinkOwnerID()
		skipOnePost(s, target)
		old := upkeepRecord(t, s.chat.Id, uniqueLinkOwnerID(), time.Now().Add(-366*day))
		before := len(s.posts())

		if err := mr.Set(staffSweepLockKey, "another-replica"); err != nil {
			t.Fatal(err)
		}
		runStaffSweep(context.Background(), s.bot)
		if row := upkeepGet(t, old); row == nil || len(s.posts()) != before {
			t.Fatalf("a replica without the lock deleted or posted: row %v, posts %d -> %d", row, before, len(s.posts()))
		}

		mr.Del(staffSweepLockKey)
		runStaffSweep(context.Background(), s.bot)
		posts := s.posts()
		if len(posts) != before+1 || !strings.HasPrefix(posts[len(posts)-1], "📎 #MORE\n") || !strings.HasSuffix(posts[len(posts)-1], s.foot()) {
			t.Fatalf("posts after the sweep = %q, want one summary more than %d", posts, before)
		}
		if row := upkeepGet(t, old); row != nil {
			t.Fatalf("the old record is still there: %+v", row)
		}
	})

	t.Run("a failed delete stops neither the link sweep nor the summaries", func(t *testing.T) {
		sweepNoPace(t)
		s := newModLogSite(t)
		skipOnePost(s, uniqueLinkOwnerID())
		before := len(s.posts())
		env := newOwnershipEnv(t)
		stale := sweepStaleGroup(t, env, "Group One")
		calls := 0
		mreqSwap(t, &modRecordDeleteOld, func(context.Context, time.Time, int) (int64, error) {
			calls++
			return 0, errors.New("db down")
		})

		runStaffSweep(context.Background(), env.bot)

		wantLinkGone(t, stale.GroupChatID)
		if calls != 1 {
			t.Errorf("the failed delete was tried %d times in one cycle, want 1", calls)
		}
		// The summary goes out through the sweeper's bot.
		posted := textsToChat(env.client, s.channel)
		if len(posted) != 1 {
			t.Errorf("summaries posted = %q (before: %d), want 1", posted, before)
		}
	})
}

// TestModRecordSweepCancelled: a shutdown that lands during a delete ends the sweep at once, with
// no warning and no summary.
func TestModRecordSweepCancelled(t *testing.T) {
	withMiniredisServer(t)
	s := newModLogSite(t)
	skipOnePost(s, uniqueLinkOwnerID())
	before := len(s.posts())
	previous := log.StandardLogger().ReplaceHooks(make(log.LevelHooks))
	t.Cleanup(func() { log.StandardLogger().ReplaceHooks(previous) })
	hook := logrustest.NewGlobal()

	for name, failed := range map[string]error{"the delete fails": context.Canceled, "the last batch succeeds": nil} {
		ctx, cancel := context.WithCancel(context.Background())
		mreqSwap(t, &modRecordDeleteOld, func(context.Context, time.Time, int) (int64, error) {
			cancel()
			return 0, failed
		})
		hook.Reset()
		sweepModRecords(ctx, s.bot)
		if got := len(s.posts()); got != before {
			t.Errorf("%s: posts %d -> %d after a cancel", name, before, got)
		}
		for _, entry := range hook.AllEntries() {
			if entry.Level <= log.WarnLevel {
				t.Errorf("%s: a cancelled sweep warned: %s", name, entry.Message)
			}
		}
	}
}

func TestModRecordMigration(t *testing.T) {
	bot := newModuleTestBot(newStaffBotClient().moduleBotClient)
	dispatcher := ext.NewDispatcher(&ext.DispatcherOpts{MaxRoutines: -1})
	LoadStaffWatchers(dispatcher)
	migrate := func(chat, to, from int64) {
		t.Helper()
		err := dispatcher.ProcessUpdate(bot, &gotgbot.Update{UpdateId: 1, Message: &gotgbot.Message{
			MessageId: 7, Date: 1, Chat: staffSupergroup(chat), MigrateToChatId: to, MigrateFromChatId: from,
		}}, nil)
		if err != nil {
			t.Fatalf("ProcessUpdate: %v", err)
		}
	}

	// Neither group is a Staff Group or linked to one.
	for name, send := range map[string]func(oldID, newID int64){
		"the old chat announces the new ID": func(oldID, newID int64) { migrate(oldID, newID, 0) },
		"the new chat names the old ID":     func(oldID, newID int64) { migrate(newID, 0, oldID) },
	} {
		oldID, newID, target := uniqueModuleChatID(), uniqueModuleChatID(), uniqueLinkOwnerID()
		id := upkeepRecord(t, oldID, target, time.Now())
		send(oldID, newID)
		if got := upkeepRecords(t, newID, target); !slices.Equal(got, []int64{id}) {
			t.Errorf("%s: records of the new chat = %v, want %d", name, got, id)
		}
		if got := upkeepRecords(t, oldID, target); len(got) != 0 {
			t.Errorf("%s: records left in the old chat: %v", name, got)
		}
	}
}

// TestForgetMeKeepsModRecords: a member cannot erase their moderation history, and Copy Settings
// does not carry it to another group.
func TestForgetMeKeepsModRecords(t *testing.T) {
	env := newChatMemoryEnv(t)
	alice := env.member("Alice")
	chatMemorySeed(t, env.chatID, alice.Id, "Has two cats")
	id := upkeepRecord(t, env.chatID, alice.Id, time.Now())

	msg := env.message(alice, "/forgetme")
	msg.Entities = []gotgbot.MessageEntity{{Type: "bot_command", Offset: 0, Length: int64(len("/forgetme"))}}
	env.deliver(msg)

	if sends := env.sends(); len(sends) != 1 || sends[0] != chatCanned(t, "chat_forgetme_done") {
		t.Fatalf("/forgetme answered %q", sends)
	}
	if got := upkeepRecords(t, env.chatID, alice.Id); !slices.Equal(got, []int64{id}) {
		t.Errorf("records after /forgetme = %v, want %d", got, id)
	}

	dst := freshCopyChat(t)
	if res := applyCopySettings(context.Background(), env.chatID, dst, alice.Id); res.Outcome == copySettingsFailed {
		t.Fatalf("copy failed: %v", res.Err)
	}
	if got := upkeepRecords(t, dst, alice.Id); len(got) != 0 {
		t.Errorf("Copy Settings copied records: %v", got)
	}
	if got := upkeepRecords(t, env.chatID, alice.Id); !slices.Equal(got, []int64{id}) {
		t.Errorf("records after Copy Settings = %v, want %d", got, id)
	}
}

func TestModRecordLogsCarryIDsOnly(t *testing.T) {
	const secret = "SENTINEL-name-reason-title"
	s := newModLogSite(t)
	s.chat.Title = secret
	target := uniqueLinkOwnerID()
	level := log.GetLevel()
	log.SetLevel(log.DebugLevel)
	t.Cleanup(func() { log.SetLevel(level) })
	previous := log.StandardLogger().ReplaceHooks(make(log.LevelHooks))
	t.Cleanup(func() { log.StandardLogger().ReplaceHooks(previous) })
	hook := logrustest.NewGlobal()

	leak := errors.New(secret)
	mreqSwap(t, &modRecordAdd, func(context.Context, modrecords.Record) (int64, error) { return 0, leak })
	mreqSwap(t, &modRecordDeleteOld, func(context.Context, time.Time, int) (int64, error) { return 0, leak })
	mreqSwap(t, &modRecordRekey, func(context.Context, int64, int64) error { return leak })
	s.client.errors["sendMessage"] = &gotgbot.TelegramError{Code: 400, Description: secret}

	e := s.rule(target, modrecords.ActionBan)
	e.TargetName, e.Reason = secret, secret
	recordModeration(s.bot, e)
	runStaffSweep(context.Background(), s.bot)
	rekeyModRecords(s.chat.Id, s.chat.Id-1)

	var lines []string
	for _, entry := range hook.AllEntries() {
		line, err := entry.String()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(line, "[ModRecord]") {
			lines = append(lines, line)
		}
		if strings.Contains(line, secret) {
			t.Errorf("a log line carries a name, reason or title: %s", line)
		}
	}
	// The failed store, the refused post, the failed delete and the failed move.
	if len(lines) != 4 {
		t.Errorf("[ModRecord] lines = %d, want 4: %q", len(lines), lines)
	}
}

// upkeepCase stores one evidence text, one spam mark and one closed report of the chat.
func upkeepCase(t *testing.T, chat int64, expires time.Time) (recordID, reportID int64) {
	t.Helper()
	ctx := context.Background()
	recordID = uniqueLinkOwnerID()
	if err := modevidence.Put(ctx, modevidence.Evidence{RecordID: recordID, ChatID: chat, ExpiresAt: expires}); err != nil {
		t.Fatalf("modevidence.Put: %v", err)
	}
	if err := spammarks.Set(ctx, chat, strings.Repeat("b", 32), spammarks.VerdictBad, 1); err != nil {
		t.Fatalf("spammarks.Set: %v", err)
	}
	report, _, _, _, err := reportcards.Open(ctx, chat, 5, 100, 1)
	if err != nil {
		t.Fatalf("reportcards.Open: %v", err)
	}
	if _, err := reportcards.Close(ctx, report.ID); err != nil {
		t.Fatalf("reportcards.Close: %v", err)
	}
	t.Cleanup(func() {
		db.DB.Where("report_id = ?", report.ID).Delete(&models.ChatReportVote{})
		for _, model := range []any{&models.ChatModEvidence{}, &models.ChatSpamMark{}, &models.ChatReport{}} {
			db.DB.Where("chat_id IN ?", []int64{chat, chat - 1}).Delete(model)
		}
	})
	return recordID, report.ID
}

// upkeepCaseRows counts the chat's evidence texts, marks and reports.
func upkeepCaseRows(t *testing.T, chat int64) [3]int64 {
	t.Helper()
	var out [3]int64
	for i, model := range []any{&models.ChatModEvidence{}, &models.ChatSpamMark{}, &models.ChatReport{}} {
		if err := db.DB.Model(model).Where("chat_id = ?", chat).Count(&out[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// TestModCaseUpkeep: the sweep deletes expired evidence and marks and closed reports older than 90
// days, and a supergroup migration moves all three.
func TestModCaseUpkeep(t *testing.T) {
	old := time.Now().Add(-91 * 24 * time.Hour).UTC()
	stale, young := uniqueModuleChatID(), uniqueModuleChatID()
	upkeepCase(t, stale, time.Now().Add(-time.Minute))
	upkeepCase(t, young, time.Now().Add(time.Hour))
	for model, column := range map[any]string{&models.ChatSpamMark{}: "created_at", &models.ChatReport{}: "closed_at"} {
		if err := db.DB.Model(model).Where("chat_id = ?", stale).Update(column, old).Error; err != nil {
			t.Fatal(err)
		}
	}

	runStaffSweep(context.Background(), newModuleTestBot(newStaffBotClient().moduleBotClient))
	if got := upkeepCaseRows(t, stale); got != [3]int64{} {
		t.Errorf("evidence, marks, reports after the sweep = %v, want none", got)
	}
	if got := upkeepCaseRows(t, young); got != [3]int64{1, 1, 1} {
		t.Errorf("young evidence, marks, reports = %v, want one each", got)
	}

	rekeyModRecords(young, young-1)
	if got := upkeepCaseRows(t, young-1); got != [3]int64{1, 1, 1} {
		t.Errorf("new chat holds %v after the migration, want one each", got)
	}
	if got := upkeepCaseRows(t, young); got != [3]int64{} {
		t.Errorf("old chat holds %v after the migration", got)
	}
}

// TestModCaseRekeySlowTable: a move that uses up its time leaves the other tables theirs.
func TestModCaseRekeySlowTable(t *testing.T) {
	chat := uniqueModuleChatID()
	upkeepCase(t, chat, time.Now().Add(time.Hour))
	mreqSwap(t, &modRecordRekey, func(ctx context.Context, _, _ int64) error {
		<-ctx.Done()
		return ctx.Err()
	})
	rekeyModRecords(chat, chat-1)
	if got := upkeepCaseRows(t, chat-1); got != [3]int64{1, 1, 1} {
		t.Errorf("new chat holds %v evidence, marks, reports, want one each", got)
	}
}
