//go:build testtools

package modules

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	log "github.com/sirupsen/logrus"
	logrustest "github.com/sirupsen/logrus/hooks/test"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// phase53Env is one group with the AI spam filter, its corrections and the reports on the real
// dispatcher. Telegram and the text provider are faked; the provider calls spam only what holds
// phase52Spam.
type phase53Env struct {
	*correctEnv
	reporters []gotgbot.User
}

// newPhase53Env builds the environment; member is the spammer.
func newPhase53Env(t *testing.T) *phase53Env {
	t.Helper()
	e := &phase53Env{correctEnv: newCorrectEnv(t)}
	withAISpamJevServer(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		probability := 0.01
		if strings.Contains(string(body), phase52Spam) {
			probability = 0.95
		}
		e.asked.Add(1)
		_, _ = w.Write([]byte(aispamDecisionBody(probability, "scam")))
	})
	LoadReports(e.dispatcher)
	// The users tracker stores a name for whoever writes; this environment does not run it.
	if err := db.DB.Model(&models.User{}).Where("user_id = ?", e.other.Id).Update("name", e.other.FirstName).Error; err != nil {
		t.Fatalf("name the user: %v", err)
	}

	admins := `{"status":"administrator","user":{"id":999,"is_bot":true,"first_name":"Xenobot-72"},"can_delete_messages":true,"can_restrict_members":true}`
	for _, admin := range []gotgbot.User{e.admin, e.other} {
		admins += "," + lockdownAdminJSON(admin.Id, true, false)
	}
	e.botSite.client.responses["getChatAdministrators"] = json.RawMessage("[" + admins + "]")

	ids := []int64{}
	for _, name := range []string{"Uma", "Vic", "Wes"} {
		user := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: name}
		e.client.members[fmt.Sprint(user.Id)] = memberJSON(user, "member")
		if err := db.DB.Create(&models.User{UserId: user.Id, Name: name}).Error; err != nil {
			t.Fatalf("create user: %v", err)
		}
		e.reporters = append(e.reporters, user)
		ids = append(ids, user.Id)
	}
	chatID := e.chat.Id
	botSiteWarnsCleanup(t, chatID)
	t.Cleanup(func() {
		db.DB.Where("report_id IN (?)", db.DB.Model(&models.ChatReport{}).Select("id").Where("chat_id = ?", chatID)).
			Delete(&models.ChatReportVote{})
		for _, model := range []any{&models.ChatReport{}, &models.ReportChatSettings{}} {
			db.DB.Where("chat_id = ?", chatID).Delete(model)
		}
		db.DB.Where("user_id IN ?", ids).Delete(&models.User{})
	})
	return e
}

// say sends text from a user to the group, as a reply to reply when it is not nil, and waits for the
// check. It returns the message's ID.
func (e *phase53Env) say(t *testing.T, from gotgbot.User, text string, reply *gotgbot.Message) int64 {
	t.Helper()
	id := e.post(t, gotgbot.Message{From: &from, Text: text, ReplyToMessage: reply}, false)
	raidPosts.wait() // a command's #SETTINGS post goes out in the background and must not land after a later one
	return id
}

// deleted reports whether the bot deleted the message.
func (e *phase53Env) deleted(id int64) bool {
	return slices.ContainsFunc(e.callsTo("deleteMessage", e.chat.Id), func(c moduleBotCall) bool {
		return fmt.Sprint(c.Params["message_id"]) == strconv.FormatInt(id, 10)
	})
}

// groupSends are the bot's messages to the group that hold s.
func (e *phase53Env) groupSends(s string) (n int) {
	for _, c := range e.callsTo("sendMessage", e.chat.Id) {
		if strings.Contains(fmt.Sprint(c.Params["text"]), s) {
			n++
		}
	}
	return n
}

// latest is the newest stored record of the group, practice ones included, and the log post.
func (e *phase53Env) latest(t *testing.T) (models.ChatModRecord, moduleBotCall) {
	t.Helper()
	rows, posts := practiceRows(t, e.chat.Id), e.callsTo("sendMessage", e.channel)
	if len(rows) == 0 || len(posts) == 0 {
		t.Fatalf("records = %d, log posts = %d, want one of each", len(rows), len(posts))
	}
	return rows[len(rows)-1], posts[len(posts)-1]
}

func TestPhase53EndToEnd(t *testing.T) {
	e := newPhase53Env(t)

	// An AI deletion, Not spam, Repost, and the same text again is left alone with no provider call.
	const offer = "BUYNOW cheap coins from our channel today"
	id := e.say(t, e.member, offer, nil)
	if !e.deleted(id) {
		t.Fatal("the spam was not deleted")
	}
	rec, post := e.latest(t)
	if got := e.press(t, e.admin, e.logChat(), post.Params["reply_markup"], spamData(spamNotSpam, rec.ID)); got != "Marked as not spam." {
		t.Fatalf("Not spam = %q", got)
	}
	e.press(t, e.admin, e.logChat(), nil, spamData(spamRepost, rec.ID))
	if n := e.groupSends(offer); n != 1 {
		t.Fatalf("reposts = %d, want 1", n)
	}
	asked := e.asked.Load()
	if id = e.say(t, e.member, offer, nil); e.deleted(id) || e.asked.Load() != asked {
		t.Fatalf("the cleared text: deleted %v, provider calls %d, want %d", e.deleted(id), e.asked.Load(), asked)
	}

	// Practice deletes nothing; Right remembers the text, and the next message is still kept.
	const second = "BUYNOW a second offer for your wallet today"
	e.say(t, e.admin, "/aispam practice", nil)
	if id = e.say(t, e.member, second, nil); e.deleted(id) {
		t.Fatal("practice deleted a message")
	}
	rec, post = e.latest(t)
	if !rec.Practice || !strings.Contains(fmt.Sprint(post.Params["text"]), "Would have deleted") {
		t.Fatalf("record %+v, post %v, want a practice", rec, post.Params["text"])
	}
	if got := e.press(t, e.admin, e.logChat(), post.Params["reply_markup"], spamData(spamRight, rec.ID)); got != "Marked as spam." {
		t.Fatalf("Right = %q", got)
	}
	third := e.say(t, e.member, "BUYNOW a third offer nobody judged before", nil)
	if again := e.say(t, e.member, second, nil); e.deleted(third) || e.deleted(again) {
		t.Fatal("practice deleted a message after Right")
	}

	// /spam on a missed message, then the same text is deleted with no provider call once On.
	const missed = "a quiet message the filter lets through"
	id = e.say(t, e.member, missed, nil)
	e.say(t, e.admin, "/spam", &gotgbot.Message{
		MessageId: id, Date: time.Now().Unix(), Chat: e.chat, From: &e.member, Text: missed,
	})
	if !e.deleted(id) {
		t.Fatal("/spam did not delete the message")
	}
	e.say(t, e.admin, "/aispam on", nil)
	asked = e.asked.Load()
	for _, text := range []string{missed, second} {
		if id = e.say(t, e.member, text, nil); !e.deleted(id) || e.asked.Load() != asked {
			t.Fatalf("marked %q: deleted %v, provider calls %d, want %d", text, e.deleted(id), e.asked.Load(), asked)
		}
	}

	// Three reporters with a threshold of 2: one card and one ping.
	e.say(t, e.admin, "/reports ping 2", nil)
	reported := &gotgbot.Message{MessageId: e.say(t, e.member, "good morning everyone", nil), Date: time.Now().Unix(), Chat: e.chat, From: &e.member}
	for _, reporter := range e.reporters {
		e.say(t, reporter, "/report", reported)
	}
	if cards, pings := e.groupSends("Report by:"), e.groupSends("reported by 2 people"); cards != 1 || pings != 1 {
		t.Errorf("cards = %d, pings = %d, want one of each", cards, pings)
	}
	edits := e.botSite.client.callsFor("editMessageText")
	if len(edits) == 0 || !strings.Contains(fmt.Sprint(edits[len(edits)-1].Params["text"]), "Reported by 3 people") {
		t.Errorf("card edits = %v, want three reporters", edits)
	}

	// Two admins press at once, each on a replica: one decides, the other is told who did.
	replica := ext.NewDispatcher(&ext.DispatcherOpts{MaxRoutines: -1})
	LoadAISpam(replica)
	e.say(t, e.member, "BUYNOW one last offer for two admins", nil)
	rec, post = e.latest(t)
	bans, answers := len(e.botSite.client.callsFor("banChatMember")), len(e.botSite.client.callsFor("answerCallbackQuery"))
	other := &correctEnv{aispamNoticeEnv: &aispamNoticeEnv{botSite: e.botSite, dispatcher: replica}}
	var wg sync.WaitGroup
	wg.Add(2)
	// Not tap: it may end the test, which only the test's own goroutine can.
	press := func(env *correctEnv, id int64, from gotgbot.User, what string) {
		defer wg.Done()
		update := &gotgbot.Update{UpdateId: id, CallbackQuery: &gotgbot.CallbackQuery{
			Id: fmt.Sprint(id), From: from, Data: spamData(what, rec.ID), ChatInstance: "phase53",
			Message: gotgbot.Message{MessageId: 555, Date: time.Now().Unix(), Chat: e.logChat()},
		}}
		if err := env.dispatcher.ProcessUpdate(e.bot, update, nil); err != nil {
			t.Errorf("ProcessUpdate: %v", err)
		}
	}
	go press(e.correctEnv, uniqueLinkOwnerID(), e.admin, spamNotSpam)
	go press(other, uniqueLinkOwnerID(), e.other, spamBan)
	wg.Wait()
	var got []string
	for _, call := range e.botSite.client.callsFor("answerCallbackQuery")[answers:] {
		got = append(got, fmt.Sprint(call.Params["text"]))
	}
	banned := len(e.botSite.client.callsFor("banChatMember")) - bans
	slices.Sort(got)
	notSpamWon := []string{"Ada already decided this.", "Marked as not spam."}
	banWon := []string{"Banned.", "Bo already decided this."}
	switch {
	case slices.Equal(got, notSpamWon) && banned == 0, slices.Equal(got, banWon) && banned == 1:
	default:
		t.Errorf("answers = %q, bans = %d, want one decision", got, banned)
	}
}

// Nothing a member wrote, and no name of a member or an admin, reaches a log line, /why or the
// export; the export is the text itself and its label.
func TestPhase53Privacy(t *testing.T) {
	e := newPhase53Env(t)
	LoadDev(e.dispatcher)
	hook := logrustest.NewGlobal()
	level := log.GetLevel()
	log.SetLevel(log.DebugLevel)
	t.Cleanup(func() { log.SetLevel(level); hook.Reset() })
	for user, name := range map[*gotgbot.User]string{&e.member: "SENTINELMEMBER", &e.admin: "SENTINELADMIN", &e.other: "SENTINELOTHER"} {
		user.FirstName = name
		if err := db.DB.Model(&models.User{}).Where("user_id = ?", user.Id).
			Assign(models.User{Name: name}).FirstOrCreate(&models.User{UserId: user.Id}).Error; err != nil {
			t.Fatalf("name the user: %v", err)
		}
	}
	e.client.members[fmt.Sprint(e.member.Id)] = memberJSON(e.member, "member")
	setImprove(t, e.chat.Id, true)

	mark := strconv.FormatInt(-e.chat.Id, 36)
	text := fmt.Sprintf("BUYNOW SENTINELTEXT %s write @sentinel_boss or 050*123*45*67 id %d", mark, e.member.Id)
	e.say(t, e.member, text, nil)
	rec, post := e.latest(t)
	e.press(t, e.admin, e.logChat(), post.Params["reply_markup"], spamData(spamNotSpam, rec.ID))
	e.press(t, e.admin, e.logChat(), nil, spamData(spamRepost, rec.ID))
	e.say(t, e.member, "BUYNOW SENTINELTEXT another one to ban", nil)
	rec, post = e.latest(t)
	if got := e.press(t, e.other, e.logChat(), post.Params["reply_markup"], spamData(spamBan, rec.ID)); got != "Banned." {
		t.Fatalf("Ban = %q", got)
	}
	id := e.say(t, e.member, "SENTINELTEXT a message to report", nil)
	reported := &gotgbot.Message{MessageId: id, Date: time.Now().Unix(), Chat: e.chat, From: &e.member, Text: "SENTINELTEXT a message to report"}
	e.say(t, e.reporters[0], "/report SENTINELTEXT reason", reported)
	e.say(t, e.admin, "/spam", reported)

	// /why, in the member's private chat. It names a ban by hand only for someone the bot met in the group.
	seedChatUsers(t, e.chat.Id, e.member.Id)
	pm := gotgbot.Chat{Id: e.member.Id, Type: "private"}
	if err := lang.ChangeUserLanguage(e.member.Id, "en"); err != nil {
		t.Fatal(err)
	}
	LoadHistory(e.dispatcher)
	before := len(e.callsTo("sendMessage", pm.Id))
	aispamProcessRawUpdate(t, e.dispatcher, e.bot, aispamMessageUpdate(pm, e.member, uniqueLinkOwnerID(), "/why"))
	why := e.callsTo("sendMessage", pm.Id)[before:]
	if len(why) != 1 {
		t.Fatalf("/why sends = %d, want 1", len(why))
	}
	answer := fmt.Sprint(why[0].Params["text"], why[0].Params["reply_markup"])
	if ban := recordActionWord(i18n.MustNewTranslator("en"), modrecords.ActionBan); ban == "" || !strings.Contains(answer, ban) {
		t.Errorf("/why does not list the ban %q: %s", ban, answer)
	}
	if strings.Contains(answer, "SENTINEL") {
		t.Errorf("/why names a person or repeats a text: %s", answer)
	}
	if rows, err := modrecords.ListForTarget(t.Context(), e.chat.Id, e.member.Id, 0, 20); err != nil || len(rows) < 3 {
		t.Fatalf("records = %d, %v, want the flows above", len(rows), err)
	}

	// The export: text, label and language, nothing that says who, where or when.
	dev := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Dev"}
	if err := db.DB.Create(&models.DevSettings{UserId: dev.Id, IsDev: true}).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.DB.Where("user_id = ?", dev.Id).Delete(&models.DevSettings{})
		db.DB.Where("user_id = ?", dev.Id).Delete(&models.User{})
	})
	aispamProcessRawUpdate(t, e.dispatcher, e.bot,
		aispamMessageUpdate(gotgbot.Chat{Id: dev.Id, Type: "private"}, dev, uniqueLinkOwnerID(), "/exportspam"))
	docs := e.botSite.client.callsFor("sendDocument")
	if len(docs) != 1 {
		t.Fatalf("documents = %d, want 1", len(docs))
	}
	mine := 0
	lines := bufio.NewScanner(strings.NewReader(documentText(t, docs[0])))
	for lines.Scan() {
		line := lines.Text()
		if !strings.Contains(line, mark) {
			continue
		}
		mine++
		var fields map[string]string
		if err := json.Unmarshal([]byte(line), &fields); err != nil || len(fields) != 3 {
			t.Fatalf("line %q: %v", line, err)
		}
		for _, secret := range []string{
			"SENTINELMEMBER", "SENTINELADMIN", "SENTINELOTHER", "sentinel_boss", "050*123",
			strconv.FormatInt(e.member.Id, 10), strconv.FormatInt(e.chat.Id, 10),
		} {
			if strings.Contains(line, secret) {
				t.Errorf("the export holds %q: %s", secret, line)
			}
		}
	}
	if mine != 1 {
		t.Errorf("exported lines of this text = %d, want 1", mine)
	}

	entries := hook.AllEntries()
	if len(entries) == 0 {
		t.Fatal("nothing was logged, so the test proves nothing")
	}
	for _, entry := range entries {
		line, err := entry.String()
		if err != nil {
			t.Fatalf("entry: %v", err)
		}
		if strings.Contains(strings.ToLower(line), "sentinel") {
			t.Errorf("a log line carries member text or a name: %s", line)
		}
	}
}
