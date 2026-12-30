//go:build testtools

package modules

import (
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"strings"
	"fmt"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/message"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/newcomers"
	"github.com/uasneppy/Xenobot-72/xenobot/db/spammarks"
)

// aiOnlyRisky turns the group's "check only newcomers and risky messages" switch.
func aiOnlyRisky(t *testing.T, chatID int64, on bool) {
	t.Helper()
	if _, err := newcomers.Set(context.Background(), chatID, 1, func(s *newcomers.Settings) { s.AIOnlyRisky = on }); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatNewcomer{})
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatNewcomerSettings{})
	})
}

func joinedNow(t *testing.T, chatID, userID int64, age time.Duration) {
	t.Helper()
	if err := newcomers.Joined(context.Background(), chatID, userID, time.Now().Add(-age)); err != nil {
		t.Fatal(err)
	}
}

func TestAISpamRisky(t *testing.T) {
	chat := gotgbot.Chat{Id: -100500, Type: "supergroup"}
	for name, c := range map[string]struct {
		msg  gotgbot.Message
		want bool
	}{
		"plain":            {gotgbot.Message{Text: "hello there"}, false},
		"link":             {gotgbot.Message{Text: "see t.me/abc"}, true},
		"forward":          {gotgbot.Message{Text: "x", ForwardOrigin: gotgbot.MessageOriginHiddenUser{}}, true},
		"story":            {gotgbot.Message{Story: &gotgbot.Story{}}, true},
		"contact":          {gotgbot.Message{Contact: &gotgbot.Contact{}}, true},
		"external quote":   {gotgbot.Message{Text: "x", ExternalReply: &gotgbot.ExternalReplyInfo{Chat: &gotgbot.Chat{Id: -100900}}}, true},
		"look-alikes":      {gotgbot.Message{Text: "еаsy mоney"}, true}, // Cyrillic е, а, о
		"plain Cyrillic":   {gotgbot.Message{Text: "привіт, як справи"}, false},
		"an ordinal":       {gotgbot.Message{Text: "Quedó en 1º lugar, el nº 5"}, false},
		"this chat quoted": {gotgbot.Message{Text: "x", Quote: &gotgbot.TextQuote{Text: "https://x.example"}}, false},
	} {
		c.msg.Chat = chat
		if got := aispamRisky(&c.msg); got != c.want {
			t.Errorf("%s: risky = %v, want %v", name, got, c.want)
		}
	}
}

func TestAISpamOnlyRisky(t *testing.T) {
	e := newCorrectEnv(t)
	aiOnlyRisky(t, e.chat.Id, true)
	trusted := e.member // no row
	newcomer := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "New"}
	joinedNow(t, e.chat.Id, newcomer.Id, 0)

	// wantAsked posts msg and fails unless it cost n provider calls.
	wantAsked := func(name string, n int64, from gotgbot.User, msg gotgbot.Message, edited bool) int64 {
		t.Helper()
		before := e.asked.Load()
		msg.From = &from
		id := e.post(t, msg, edited)
		if got := e.asked.Load() - before; got != n {
			t.Errorf("%s: provider calls = %d, want %d", name, got, n)
		}
		return id
	}
	const plain = "a perfectly ordinary message"

	wantAsked("new, plain", 1, newcomer, gotgbot.Message{Text: plain}, false)
	kept, shed, failed := aispamKept.Load(), aispamShed.Load(), aispamFailed.Load()
	id := wantAsked("trusted, plain", 0, trusted, gotgbot.Message{Text: plain}, false)
	if aispamKept.Load() != kept || aispamShed.Load() != shed || aispamFailed.Load() != failed {
		t.Error("a skipped message was counted")
	}
	wantAsked("edited, still plain", 0, trusted, gotgbot.Message{MessageId: id, Text: plain + "!"}, true)
	wantAsked("edited into a link", 1, trusted, gotgbot.Message{MessageId: id, Text: plain + " t.me/x"}, true)
	wantAsked("the same link edit", 0, trusted, gotgbot.Message{MessageId: id, Text: plain + " t.me/x"}, true)
	wantAsked("trusted, link", 1, trusted, gotgbot.Message{Text: "come to https://x.example"}, false)
	wantAsked("trusted, forward", 1, trusted, gotgbot.Message{Text: plain, ForwardOrigin: gotgbot.MessageOriginHiddenUser{}}, false)
	wantAsked("trusted, quote from another chat", 1, trusted, gotgbot.Message{
		Text: plain, ExternalReply: &gotgbot.ExternalReplyInfo{Chat: &gotgbot.Chat{Id: -100900}},
		Quote: &gotgbot.TextQuote{Text: "buy now"},
	}, false)

	// A mark of the group costs nothing, so it still decides.
	good, bad := "a text the group called good", "a text the group called spam"
	for text, verdict := range map[string]string{good: spammarks.VerdictGood, bad: spammarks.VerdictBad} {
		fingerprint := spamFingerprint(moderationViewOf(&gotgbot.Message{Text: text}))
		if err := spammarks.Set(context.Background(), e.chat.Id, fingerprint, verdict, 1); err != nil {
			t.Fatal(err)
		}
	}
	deletes := len(e.botSite.client.callsFor("deleteMessage"))
	wantAsked("marked good", 0, trusted, gotgbot.Message{Text: good}, false)
	if got := len(e.botSite.client.callsFor("deleteMessage")); got != deletes {
		t.Errorf("a text marked good was deleted")
	}
	wantAsked("marked spam", 0, trusted, gotgbot.Message{Text: bad}, false)
	if got := len(e.botSite.client.callsFor("deleteMessage")); got != deletes+1 {
		t.Errorf("deletes of a text marked spam = %d, want 1", got-deletes)
	}

	t.Run("unreadable row is judged", func(t *testing.T) {
		mreqSwap(t, &newcomerStateLookup, func(context.Context, int64, int64) (bool, bool, error) { return false, false, errors.New("down") })
		wantAsked("row", 1, trusted, gotgbot.Message{Text: plain}, false)
	})
	t.Run("staff group", func(t *testing.T) {
		mreqSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return &models.StaffGroup{} })
		wantAsked("staff group", 1, trusted, gotgbot.Message{Text: plain}, false)
	})
	t.Run("option off", func(t *testing.T) {
		aiOnlyRisky(t, e.chat.Id, false)
		mreqSwap(t, &newcomerStateLookup, func(context.Context, int64, int64) (bool, bool, error) {
			t.Error("the row was read with the option off")
			return false, false, nil
		})
		wantAsked("off", 1, trusted, gotgbot.Message{Text: plain}, false)
	})
}

// Practice predicts what the filter would do when on, so it skips the same messages.
func TestAISpamOnlyRiskyPractice(t *testing.T) {
	defer raidPosts.wait()
	e := newCorrectEnv(t)
	aiOnlyRisky(t, e.chat.Id, true)
	practiceMode(t, e.chat.Id)
	e.post(t, gotgbot.Message{Text: "a perfectly ordinary message"}, false)
	if got, rows := e.asked.Load(), practiceRows(t, e.chat.Id); got != 0 || len(rows) != 0 {
		t.Fatalf("plain: %d calls, %d records, want none", got, len(rows))
	}
	e.post(t, gotgbot.Message{Text: "come to https://x.example"}, false)
	if got, rows := e.asked.Load(), practiceRows(t, e.chat.Id); got != 1 || len(rows) != 1 {
		t.Fatalf("link: %d calls, %d records, want one", got, len(rows))
	}
}

// The raid text check still judges what the filter skips, and no message is paid for twice.
func TestAISpamOnlyRiskyRaid(t *testing.T) {
	defer raidPosts.wait()
	for _, mode := range []aispam.Mode{aispam.ModeOn, aispam.ModePractice} {
		e := newCorrectEnv(t)
		aiOnlyRisky(t, e.chat.Id, true)
		mreqSwap(t, &raidSettingsLookup, func(context.Context, int64) (*models.ChatRaidDetection, error) {
			return &models.ChatRaidDetection{AIEnabled: true, AIThreshold: 500}, nil
		})
		e.dispatcher.AddHandlerToGroup(handlers.NewMessage(message.All, lockdownModule.raidAIWatcher), raidAIGroup)
		if err := aispam.SetMode(context.Background(), e.chat.Id, mode); err != nil {
			t.Fatal(err)
		}
		// Joined in the last 24 hours for the raid check, with no newcomer row.
		if _, err := e.redis.ZAdd(raidKey(e.chat.Id, raidPartJoined), float64(raidNow().UnixMilli()), "42"); err != nil {
			t.Fatal(err)
		}
		joiner := gotgbot.User{Id: 42, FirstName: "raider"}
		for i, c := range []struct {
			text string
			want int64
		}{
			{"the same words again and again", 0}, // skipped, and not yet a raid candidate
			{"the same words again and again", 1}, // a repeat: the raid check asks
			{"a link t.me/spam for everyone", 1},  // risky: the filter asks
		} {
			before := e.asked.Load()
			e.post(t, gotgbot.Message{From: &joiner, Text: c.text}, false)
			raidAIJobs.wait()
			if got := e.asked.Load() - before; got != c.want {
				t.Errorf("mode %v, message %d: provider calls = %d, want %d", mode, i, got, c.want)
			}
		}
	}
}

// A picture check asks for members who joined in the last 24 hours or are still new.
func TestAISpamPicturesStillNew(t *testing.T) {
	env := newPictureEnv(t)
	pictureSwitches(t, env.chat.Id, true, true)
	raidAIOff(t, env.chat.Id)
	aiOnlyRisky(t, env.chat.Id, true)
	members := env.newMembers(3, 72*time.Hour)
	joinedNow(t, env.chat.Id, members[0].Id, 72*time.Hour) // still new: nothing counted yet
	joinedNow(t, env.chat.Id, members[1].Id, 72*time.Hour)

	send := func(who gotgbot.User, tag string, want int) {
		t.Helper()
		env.sendMedia(who, gotgbot.Message{Photo: photoNamed(tag)})
		env.settleAI()
		if got := env.claudeRequests(); got != want {
			t.Errorf("%s: provider requests = %d, want %d", tag, got, want)
		}
	}
	send(members[2], "sn0", 0) // trusted
	send(members[0], "sn1", 1)
	mreqSwap(t, &newcomerStateLookup, func(context.Context, int64, int64) (bool, bool, error) { return false, false, errors.New("down") })
	send(members[1], "sn2", 1) // an unreadable row leaves the 24 hour rule alone
}

// A Staff Group's members get no picture check for being new: only the 24 hour rule stays.
func TestAISpamPicturesStaffGroup(t *testing.T) {
	env := newPictureEnv(t)
	pictureSwitches(t, env.chat.Id, true, true)
	raidAIOff(t, env.chat.Id)
	aiOnlyRisky(t, env.chat.Id, true)
	member := env.newMembers(1, 72*time.Hour)[0]
	joinedNow(t, env.chat.Id, member.Id, 72*time.Hour) // still new
	mreqSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return &models.StaffGroup{} })
	env.sendMedia(member, gotgbot.Message{Photo: photoNamed("sg1")})
	env.settleAI()
	if got := env.claudeRequests(); got != 0 {
		t.Errorf("provider requests = %d, want 0", got)
	}
}

// While the provider is paused a skipped message still meets the group's marks, and nothing else.
func TestAISpamOnlyRiskyWhilePaused(t *testing.T) {
	e := newCorrectEnv(t)
	aiOnlyRisky(t, e.chat.Id, true)
	const bad, plain = "a known bad advertisement text", "a long sentence nobody marked at all"
	fingerprint := spamFingerprint(moderationViewOf(&gotgbot.Message{Text: bad}))
	if err := spammarks.Set(context.Background(), e.chat.Id, fingerprint, spammarks.VerdictBad, 1); err != nil {
		t.Fatal(err)
	}
	for range aispamBreakerFailures {
		aispamBreakerRecordFailure(e.chat.Id)
	}
	kept, shed, failed := aispamKept.Load(), aispamShed.Load(), aispamFailed.Load()
	e.post(t, gotgbot.Message{Text: plain}, false)
	if got := len(e.botSite.client.callsFor("deleteMessage")); got != 0 || e.asked.Load() != 0 {
		t.Fatalf("plain: deletes %d, provider calls %d", got, e.asked.Load())
	}
	if aispamKept.Load() != kept || aispamShed.Load() != shed || aispamFailed.Load() != failed {
		t.Error("the skipped message was counted")
	}
	e.post(t, gotgbot.Message{Text: bad}, false)
	if got := len(e.botSite.client.callsFor("deleteMessage")); got != 1 || e.asked.Load() != 0 {
		t.Errorf("marked spam: deletes %d, provider calls %d", got, e.asked.Load())
	}
}

// /aispam says that only newcomers and risky messages are checked while that is so.
func TestAISpamStatusNamesOnlyRisky(t *testing.T) {
	withModerationGoldenLocales(t)
	env := newPictureEnv(t)
	LoadAISpam(env.dispatcher)
	code, err := lang.LoadGroupLanguageContext(context.Background(), env.chat.Id)
	if err != nil {
		t.Fatal(err)
	}
	note, _ := i18n.MustNewTranslator(code).GetString("aispam_only_risky_notice")
	for _, on := range []bool{false, true} {
		pictureSwitches(t, env.chat.Id, true, false)
		aiOnlyRisky(t, env.chat.Id, on)
		before := len(env.fake.sentTo(env.chat.Id))
		env.dispatchMessage(env.chat, gotgbot.Message{
			From: &env.admin, Text: "/aispam", Entities: []gotgbot.MessageEntity{{Type: "bot_command", Length: 7}},
		})
		sent := env.fake.sentTo(env.chat.Id)
		if len(sent) != before+1 {
			t.Fatalf("option %v: replies = %d, want one", on, len(sent)-before)
		}
		reply := fmt.Sprint(sent[len(sent)-1])
		if got := note != "" && strings.Contains(reply, note); got != on {
			t.Errorf("option %v: /aispam names it = %v: %s", on, got, reply)
		}
	}
}
